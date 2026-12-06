import React, { useEffect } from "react";
import { Box, Text, useInput } from "ink";
import type { Key } from "ink";
import chalk from "chalk";
import { useTextInput } from "../hooks/useTextInput.js";

export interface TextInputProps {
  value: string;
  onChange: (value: string) => void;
  onSubmit?: (value: string) => void;
  onTab?: () => string | undefined;
  onEscape?: () => void;
  focus: boolean;
  columns: number;
  prompt?: string;
  placeholder?: string;
  multiline?: boolean;
  maxVisibleLines?: number;
  getPromptHistory?: () => readonly string[];
  enableCtrlShortcuts?: boolean;
  mask?: string;
  cursorChar?: string;
  onBeforeInput?: (input: string, key: Key, setOffset: (offset: number) => void) => boolean;
  onCaretChange?: (offset: number) => void;
  onUnhandledInput?: (input: string, key: Key) => void;
}

export function TextInput({
  value,
  onChange,
  onSubmit,
  onTab,
  onEscape,
  focus,
  columns,
  placeholder,
  multiline = true,
  maxVisibleLines,
  getPromptHistory,
  enableCtrlShortcuts = true,
  mask,
  cursorChar: cursorCharProp,
  onBeforeInput,
  onCaretChange,
  onUnhandledInput,
}: TextInputProps): React.ReactElement {
  const inputState = useTextInput({
    value,
    onChange,
    onSubmit,
    onTab,
    onEscape,
    multiline,
    maxVisibleLines,
    getPromptHistory,
    enableCtrlShortcuts,
    mask: mask ?? "",
    cursorChar: cursorCharProp ?? (focus ? " " : ""),
    invert: chalk.inverse,
    columns,
    onUnhandledInput,
  });

  useEffect(() => {
    onCaretChange?.(inputState.offset);
  }, [inputState.offset, onCaretChange]);

  useInput((input, key) => {
    if (onBeforeInput?.(input, key, inputState.setOffset)) {
      return;
    }
    inputState.onInput(input, key);
  }, { isActive: focus });

  if (!value && placeholder) {
    return (
      <Box flexDirection="column">
        <Text wrap="truncate">
          {focus ? chalk.inverse(placeholder[0] || " ") : (placeholder[0] || "")}
          <Text dimColor>{placeholder.slice(1)}</Text>
        </Text>
      </Box>
    );
  }

  return (
    <Box flexDirection="column">
      <Text>{inputState.renderedValue}</Text>
    </Box>
  );
}
