import React from "react";
import { Box, Text, useStdout } from "ink";
import { TextInput } from "./TextInput.js";
import { formatModelFieldValue } from "./ModelEditor.js";
import type { ModelProvider } from "../types.js";
import { CLI_ACCENT_COLOR } from "../utils/terminal.js";

export const PROVIDERS: { value: ModelProvider; label: string }[] = [
  { value: "openai", label: "OpenAI Compatible" },
  { value: "anthropic", label: "Anthropic" },
  { value: "deepseek", label: "DeepSeek" },
  { value: "gemini", label: "Google Gemini" },
];

interface ProviderEditorProps {
  name: string;
  protocol: ModelProvider;
  baseUrl: string;
  apiKey: string;
  focusIndex: number;
  protocolSelect: boolean;
  protocols: ModelProvider[];
  baseUrlPlaceholder?: string;
  onNameChange: (value: string) => void;
  onBaseUrlChange: (value: string) => void;
  onApiKeyChange: (value: string) => void;
}

export function ProviderEditor({ name, protocol, baseUrl, apiKey, focusIndex, protocolSelect, protocols, baseUrlPlaceholder, onNameChange, onBaseUrlChange, onApiKeyChange }: ProviderEditorProps): React.ReactElement {
  const { stdout } = useStdout();
  const valueColumns = Math.max(12, (stdout?.columns || 80) - 26);
  const label = (index: number, text: string) => <Box width={14}><Text color={focusIndex === index ? "white" : "gray"}>{focusIndex === index ? "> " : "  "}{text}</Text></Box>;
  const field = (index: number, text: string, value: string, onChange: (value: string) => void, mask = false, placeholder?: string) => (
    <Box>
      {label(index, text)}
      {focusIndex === index && !protocolSelect
        ? <TextInput value={value} onChange={onChange} focus columns={valueColumns} multiline={false} enableCtrlShortcuts={false} placeholder={placeholder} mask={mask ? "*" : undefined} />
        : <Text color="gray">{formatModelFieldValue(value, valueColumns, { mask })}</Text>}
    </Box>
  );
  return (
    <Box flexDirection="column">
      <Text bold color={CLI_ACCENT_COLOR}>Provider Editor</Text>
      {field(0, "Name", name, onNameChange)}
      <Box>{label(1, "Protocol")}<Text color={CLI_ACCENT_COLOR}>{PROVIDERS.find(item => item.value === protocol)!.label}</Text>{focusIndex === 1 && protocols.length > 1 && <Text color="gray">  Enter to change</Text>}</Box>
      {focusIndex === 1 && protocolSelect && <Box marginLeft={14} flexDirection="column">{PROVIDERS.filter(item => protocols.includes(item.value)).map(item => <Text key={item.value} color={item.value === protocol ? "white" : "gray"}>{item.value === protocol ? "❯ " : "  "}{item.label}</Text>)}</Box>}
      {field(2, "Base URL", baseUrl, onBaseUrlChange, false, baseUrlPlaceholder)}
      {field(3, "API Key", apiKey, onApiKeyChange, true)}
      <Text color="gray">Editing: blank keeps the key; "-" clears it for keyless endpoints.</Text>
    </Box>
  );
}
