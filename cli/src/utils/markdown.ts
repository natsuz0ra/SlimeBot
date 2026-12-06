/**
 * Terminal Markdown rendering (custom implementation).
 * Uses marked lexer tokens and recursively formats them.
 */

import chalk from "chalk";
import { marked, type Token } from "marked";
import { CLI_ACCENT_COLOR } from "./terminal.js";

const EOL = "\n";
let configured = false;

export function configureMarked(): void {
  if (configured) return;
  configured = true;
  marked.setOptions({
    gfm: true,
    breaks: true,
  });
}

export function formatToken(
  token: Token,
  listDepth = 0,
  orderedListNumber: number | null = null,
  parent: Token | null = null,
  compact = false,
): string {
  switch (token.type) {
    case "heading": {
      const content = (token.tokens ?? [])
        .map((child) => formatToken(child, 0, null, token, compact))
        .join("");
      if (token.depth === 1) {
        return `${chalk.bold.underline(content)}${EOL}`;
      }
      return `${chalk.bold(content)}${EOL}`;
    }
    case "strong":
      return chalk.bold(
        (token.tokens ?? [])
          .map((child) => formatToken(child, listDepth, orderedListNumber, token, compact))
          .join(""),
      );
    case "em":
      return chalk.italic(
        (token.tokens ?? [])
          .map((child) => formatToken(child, listDepth, orderedListNumber, token, compact))
          .join(""),
      );
    case "code":
      return `${token.text}${EOL}`;
    case "codespan":
      return chalk.hex(CLI_ACCENT_COLOR)(token.text);
    case "paragraph":
      return `${(token.tokens ?? []).map((child) => formatToken(child, 0, null, token, compact)).join("")}${compact ? "" : EOL}`;
    case "blockquote": {
      const inner = (token.tokens ?? [])
        .map((child) => formatToken(child, 0, null, token, compact))
        .join("");
      return inner
        .split(EOL)
        .map((line) => (line.trim() ? `│ ${line}` : line))
        .join(EOL);
    }
    case "list":
      return token.items
        .map((item: Token, index: number) => formatToken(
          item,
          listDepth,
          token.ordered ? (token.start || 1) + index : null,
          token,
          compact,
        ))
        .join("");
    case "list_item":
      return (token.tokens ?? [])
        .map(
          (child) => `${"  ".repeat(listDepth)}${formatToken(
            child,
            listDepth + 1,
            orderedListNumber,
            token,
            compact,
          )}`,
        )
        .join("");
    case "text":
      if (parent?.type === "list_item") {
        const bullet = orderedListNumber === null ? "-" : orderedListNumber + ".";
        const marker = parent.task ? bullet + " " + (parent.checked ? "[x]" : "[ ]") : bullet;
        const inner = token.tokens
          ? token.tokens.map((child) => formatToken(child, listDepth, orderedListNumber, token, compact)).join("")
          : token.text;
        return `${marker} ${inner}${EOL}`;
      }
      return token.text;
    case "link": {
      const textContent = (token.tokens ?? [])
        .map((child) => formatToken(child, listDepth, orderedListNumber, token, compact))
        .join("")
        .trim();
      return textContent && token.text !== token.href
        ? chalk.underline(textContent) + " (" + token.href + ")"
        : chalk.underline(textContent || token.href);
    }
    case "br":
      return EOL;
    case "space":
      return compact ? "" : EOL;
    case "escape":
      return token.text;
    case "del":
      return chalk.strikethrough((token.tokens ?? []).map(
        child => formatToken(child, listDepth, orderedListNumber, token, compact),
      ).join(""));
    case "hr":
      return chalk.gray("────") + EOL;
    case "def":
    case "html":
      return "";
    default:
      return "";
  }
}
