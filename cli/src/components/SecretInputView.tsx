import { Box, Text, useInput } from "ink";
import { useEffect, useReducer, useRef, useState } from "react";
import { invalidSecretFieldIndex, validSecretValue, type SecretRequest, type SecretValues } from "../../../shared/chat-protocol/secretRequest.js";
import { CLI_THEME } from "../utils/theme.js";

interface Props {
  request: SecretRequest;
  onSubmit: (values: SecretValues | null) => boolean;
  columns: number;
}

export function formatSecretInputValue(value: string, sensitive: boolean, revealed: boolean): string {
  return sensitive && !revealed ? "\u2022".repeat([...value].length) : value;
}

export function getSecretInputTarget(index: number, fieldCount: number, backwards = false): number {
  return (index + (backwards ? fieldCount - 1 : 1)) % fieldCount;
}

export default function SecretInputView({ request, onSubmit, columns }: Props) {
  const values = useRef<SecretValues>(Object.create(null));
  const [index, setIndex] = useState(0);
  const [revealed, setRevealed] = useState(false);
  const [notice, setNotice] = useState("");
  const [, redraw] = useReducer((revision: number) => revision + 1, 0);
  const { fields } = request;
  const allOptional = fields.every((entry) => !entry.required);
  const field = fields[index]!;

  useEffect(() => () => {
    values.current = Object.create(null);
  }, []);

  function focus(next: number) {
    setIndex(next);
    setRevealed(false);
    setNotice("");
  }

  function submit(approved: boolean) {
    if (approved) {
      const missing = invalidSecretFieldIndex(fields, values.current);
      if (missing >= 0) {
        focus(missing);
        setNotice("Fill in all required fields before saving.");
        return;
      }
      if (!Object.values(values.current).some(Boolean)) {
        setNotice("Enter a value or press Esc to skip.");
        return;
      }
    }
    const previous = values.current;
    values.current = Object.create(null);
    setRevealed(false);
    if (!onSubmit(approved ? previous : null)) {
      values.current = previous;
      setNotice("Submission failed. Check the connection and try again.");
    } else {
      for (const name of Object.keys(previous)) delete previous[name];
    }
    redraw();
  }

  useInput((input, key) => {
    if (key.escape) return submit(false);
    if (key.ctrl && (input === "c" || input === "C")) return submit(false);
    if (key.ctrl && (input === "r" || input === "R") && field.sensitive) {
      setRevealed((current) => !current);
      return;
    }
    if (key.tab) return focus(getSecretInputTarget(index, fields.length, key.shift));
    if (key.return) {
      if (index === fields.length - 1) return submit(true);
      return focus(getSecretInputTarget(index, fields.length));
    }
    if (key.ctrl || key.meta || key.leftArrow || key.rightArrow || key.upArrow || key.downArrow) return;
    const current = values.current[field.name] ?? "";
    if (key.backspace || key.delete) {
      values.current[field.name] = [...current].slice(0, -1).join("");
    } else {
      // Prevent terminal control characters and multiline paste from being echoed.
      if (!input || /[\u0000-\u001f\u007f-\u009f]/u.test(input)) return;
      const updated = current + input;
      if (!validSecretValue(updated)) {
        setNotice("This value exceeds the size limit.");
        return;
      }
      values.current[field.name] = updated;
    }
    setNotice("");
    redraw();
  });

  return (
    <Box flexDirection="column" width={Math.min(columns, 80)} borderStyle="round" paddingX={1}>
      <Text bold color={CLI_THEME.accent}>{request.label}</Text>
      <Text>{request.reason}</Text>
      {request.url && <Text color={CLI_THEME.accent}>{request.url}</Text>}
      <Text color={CLI_THEME.hint}>Values go into local temporary files. The model receives only the paths.</Text>
      <Box marginY={1} flexDirection="column">
        {fields.map((entry, fieldIndex) => {
          const active = index === fieldIndex;
          const value = values.current[entry.name] ?? "";
          return (
            <Text key={entry.name} color={active ? CLI_THEME.accent : undefined} wrap="truncate-end">
              {active ? "> " : "  "}{entry.label}{entry.required ? "" : " (optional)"}{"  "}
              {value ? formatSecretInputValue(value, entry.sensitive, active && revealed) : <Text dimColor>{entry.placeholder}</Text>}
            </Text>
          );
        })}
      </Box>
      {notice && <Text color={CLI_THEME.warning}>{notice}</Text>}
      <Text color={CLI_THEME.hint}>
        {fields.length > 1 ? "Tab switch fields · " : ""}
        Enter {index === fields.length - 1 ? "save securely" : "next field"} · Esc {allOptional ? "skip" : "decline"}
        {field.sensitive ? (revealed ? " · Ctrl+R hide" : " · Ctrl+R reveal") : ""}
      </Text>
    </Box>
  );
}
