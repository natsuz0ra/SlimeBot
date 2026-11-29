export type ApprovalMode = "standard" | "auto_review" | "auto";
export const THINKING_LEVELS = ["off", "minimal", "low", "medium", "high", "xhigh", "max"] as const;
export type ThinkingLevel = (typeof THINKING_LEVELS)[number];

export interface ThinkingCapability {
  supported: boolean;
  mode: "none" | "always" | "toggle" | "levels" | "budget" | "unknown";
  canDisable: boolean;
  alwaysOn?: boolean;
  levels?: ThinkingLevel[];
  defaultLevel?: ThinkingLevel;
}

export interface QAQuestion {
  id: string;
  question: string;
  options: string[];
  option_descriptions?: string[];
}

export interface QAAnswer {
  questionId: string;
  selectedOption: number;
  customAnswer: string;
}
