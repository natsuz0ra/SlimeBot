import { useEffect, useMemo, useRef, useState } from "react";
import stripAnsi from "strip-ansi";
import type { Key } from "ink";
import { rawControlLetter } from "../utils/shortcuts.js";
import {
  Cursor,
  getLastKill,
  pushToKillRing,
  recordYank,
  resetKillAccumulation,
  resetYankState,
  updateYankLength,
  yankPop,
} from "../utils/Cursor.js";

type MaybeCursor = void | Cursor;
type InputHandler = (input: string) => MaybeCursor;
type InputMapper = (input: string) => MaybeCursor;
const NOOP_HANDLER: InputHandler = () => {};

function isRawNewlineInput(input: string): boolean {
  return input === "\n";
}

interface PromptHistory {
  index: number;
  draft: string;
  draftOffset: number;
}

export function navigatePromptHistory(
  prompts: readonly string[], previous: PromptHistory | undefined, direction: -1 | 1, value: string, offset: number,
): { history?: PromptHistory; value: string; offset: number } | undefined {
  const index = (previous?.index ?? prompts.length) + direction;
  if (index < 0 || index > prompts.length || (!previous && index === prompts.length)) return;
  if (index === prompts.length && previous) return { value: previous.draft, offset: previous.draftOffset };

  const prompt = prompts[index];
  if (prompt === undefined) return;
  return {
    history: { index, draft: previous?.draft ?? value, draftOffset: previous?.draftOffset ?? offset },
    value: prompt,
    offset: prompt.length,
  };
}

export function shouldInsertNewlineOnEnter(
  multiline: boolean,
  hasSubmitHandler: boolean,
  key: Key,
  input: string,
): boolean {
  if (!multiline) {
    return false;
  }
  if (!hasSubmitHandler) {
    return true;
  }
  return key.meta || key.shift || key.ctrl || isRawNewlineInput(input);
}

function mapInput(inputMap: Array<[string, InputHandler]>): InputMapper {
  const map = new Map(inputMap);
  return (input: string): MaybeCursor => {
    return (map.get(input) ?? NOOP_HANDLER)(input);
  };
}

export interface UseTextInputProps {
  value: string;
  onChange: (value: string) => void;
  onSubmit?: (value: string) => void;
  onEscape?: () => void;
  onTab?: () => string | undefined;
  multiline?: boolean;
  enableCtrlShortcuts?: boolean;
  mask?: string;
  cursorChar: string;
  invert: (text: string) => string;
  columns: number;
  maxVisibleLines?: number;
  getPromptHistory?: () => readonly string[];
  onUnhandledInput?: (input: string, key: Key) => void;
}

export interface TextInputState {
  onInput: (input: string, key: Key) => boolean;
  renderedValue: string;
  offset: number;
  setOffset: (offset: number) => void;
  cursorLine: number;
  cursorColumn: number;
}

export function useTextInput({
  value,
  onChange,
  onSubmit,
  onEscape,
  onTab,
  multiline = true,
  enableCtrlShortcuts = true,
  mask = "",
  cursorChar,
  invert,
  columns,
  maxVisibleLines,
  getPromptHistory,
  onUnhandledInput,
}: UseTextInputProps): TextInputState {
  const [offset, setOffset] = useState(() => value.length);
  const historyRef = useRef<PromptHistory | undefined>(undefined);
  const recalledValue = useRef<string | undefined>(undefined);

  useEffect(() => {
    if (value !== recalledValue.current) historyRef.current = undefined;
    setOffset((current) => Math.max(0, Math.min(value.length, current)));
  }, [value]);

  const cursor = useMemo(() => {
    return Cursor.fromText(value, columns, offset);
  }, [columns, offset, value]);

  function killToLineEnd(): Cursor {
    const { cursor: newCursor, killed } = cursor.deleteToLineEnd();
    pushToKillRing(killed, "append");
    return newCursor;
  }

  function killToLineStart(): Cursor {
    const { cursor: newCursor, killed } = cursor.deleteToLineStart();
    pushToKillRing(killed, "prepend");
    return newCursor;
  }

  function killWordBefore(): Cursor {
    const { cursor: newCursor, killed } = cursor.deleteWordBefore();
    pushToKillRing(killed, "prepend");
    return newCursor;
  }

  function yank(): Cursor {
    const text = getLastKill();
    if (text.length === 0) {
      return cursor;
    }
    const startOffset = cursor.offset;
    const newCursor = cursor.insert(text);
    recordYank(startOffset, text.length);
    return newCursor;
  }

  function handleYankPop(): Cursor {
    const popResult = yankPop();
    if (!popResult) {
      return cursor;
    }
    const { text, start, length } = popResult;
    const before = cursor.text.slice(0, start);
    const after = cursor.text.slice(start + length);
    const newText = before + text + after;
    const newOffset = start + text.length;
    updateYankLength(text.length);
    return Cursor.fromText(newText, columns, newOffset);
  }

  function moveVertically(direction: -1 | 1): Cursor {
    const byWrappedLine = direction === -1 ? cursor.up() : cursor.down();
    if (!byWrappedLine.equals(cursor)) return byWrappedLine;
    if (multiline) {
      const byLogicalLine = direction === -1 ? cursor.upLogicalLine() : cursor.downLogicalLine();
      if (!byLogicalLine.equals(cursor)) return byLogicalLine;
    }
    return cursor;
  }

  function verticalOrHistory(direction: -1 | 1): Cursor {
    const nextCursor = moveVertically(direction);
    if (!nextCursor.equals(cursor) || !getPromptHistory) return nextCursor;
    const next = navigatePromptHistory(getPromptHistory(), historyRef.current, direction, value, offset);
    if (!next) return cursor;
    historyRef.current = next.history;
    recalledValue.current = next.value;
    return Cursor.fromText(next.value, columns, next.offset);
  }

  function handleEnter(key: Key, input: string): MaybeCursor {
    if (shouldInsertNewlineOnEnter(multiline, Boolean(onSubmit), key, input)) {
      return cursor.insert("\n");
    }
    historyRef.current = undefined;
    onSubmit?.(value);
    return cursor;
  }

  const handleCtrl = mapInput([
    ["a", () => cursor.startOfLine()],
    ["b", () => cursor.left()],
    ["d", () => cursor.del()],
    ["e", () => cursor.endOfLine()],
    ["f", () => cursor.right()],
    ["h", () => cursor.deleteTokenBefore() ?? cursor.backspace()],
    ["k", killToLineEnd],
    ["n", () => moveVertically(1)],
    ["p", () => moveVertically(-1)],
    ["u", killToLineStart],
    ["w", killWordBefore],
    ["y", yank],
  ]);

  const handleMeta = mapInput([
    ["b", () => cursor.prevWord()],
    ["f", () => cursor.nextWord()],
    ["d", () => cursor.deleteWordAfter()],
    ["y", handleYankPop],
  ]);

  function mapKey(key: Key, input: string): InputMapper {
    switch (true) {
      case key.escape:
        return () => {
          historyRef.current = undefined;
          onEscape?.();
          return cursor;
        };
      case key.leftArrow && (key.ctrl || key.meta):
        return () => cursor.prevWord();
      case key.rightArrow && (key.ctrl || key.meta):
        return () => cursor.nextWord();
      case key.backspace || key.delete:
        return key.meta || key.ctrl
          ? killWordBefore
          : () => cursor.deleteTokenBefore() ?? cursor.backspace();
      case key.home:
        return () => cursor.startOfLine();
      case key.end:
        return () => cursor.endOfLine();
      case key.pageDown:
        return () => cursor.endOfLine();
      case key.pageUp:
        return () => cursor.startOfLine();
      case key.return:
        return () => handleEnter(key, input);
      case key.ctrl:
        return enableCtrlShortcuts ? value => handleCtrl(rawControlLetter(value) || value.toLowerCase()) : () => cursor;
      case key.meta:
        return handleMeta;
      case key.tab:
        return () => {
          const next = onTab?.();
          if (!next || next === value) {
            return cursor;
          }
          return Cursor.fromText(next, columns, next.length);
        };
      case key.upArrow && !key.shift:
        return () => verticalOrHistory(-1);
      case key.downArrow && !key.shift:
        return () => verticalOrHistory(1);
      case key.leftArrow:
        return () => cursor.left();
      case key.rightArrow:
        return () => cursor.right();
      case Boolean(rawControlLetter(input)):
        if (isRawNewlineInput(input)) {
          return () => handleEnter(key, input);
        }
        if (enableCtrlShortcuts) {
          const letter = rawControlLetter(input);
          if (letter) {
            return () => handleCtrl(letter);
          }
        }
        return () => undefined;
      default:
        return (input: string): MaybeCursor => {
          const text = stripAnsi(input).replace(/\r/g, "\n");
          if (text.length === 0) {
            return cursor;
          }
          return cursor.insert(text);
        };
    }
  }

  function isKillKey(key: Key, input: string): boolean {
    if (key.ctrl && (input === "k" || input === "u" || input === "w")) {
      return true;
    }
    if (key.meta && (key.backspace || key.delete)) {
      return true;
    }
    return false;
  }

  function isYankKey(key: Key, input: string): boolean {
    return (key.ctrl || key.meta) && input === "y";
  }

  function onInput(input: string, key: Key): boolean {
    if (!isKillKey(key, input)) {
      resetKillAccumulation();
    }
    if (!isYankKey(key, input)) {
      resetYankState();
    }

    const nextCursor = mapKey(key, input)(input);
    if (!nextCursor) {
      onUnhandledInput?.(input, key);
      return false;
    }

    if (cursor.text !== nextCursor.text) {
      if (nextCursor.text !== recalledValue.current) historyRef.current = undefined;
      onChange(nextCursor.text);
    }
    if (offset !== nextCursor.offset) {
      setOffset(nextCursor.offset);
    }
    return true;
  }

  const position = cursor.getPosition();

  return {
    onInput,
    renderedValue: cursor.render(cursorChar, mask, invert, undefined, maxVisibleLines),
    offset,
    setOffset,
    cursorLine: position.line - cursor.getViewportStartLine(maxVisibleLines),
    cursorColumn: position.column,
  };
}
