import hljs from "highlight.js";
import stripAnsi from "strip-ansi";

const entities: Record<string, string> = {
  "&amp;": "&", "&lt;": "<", "&gt;": ">", "&quot;": '"', "&#39;": "'",
};

export function highlightTerminalCode(
  text: string,
  language: string | undefined,
  style: (scope: string) => string | undefined,
  foreground = "\x1b[39m",
): string {
  const code = stripAnsi(text).replace(/\x1b/g, "");
  if (!language || !hljs.getLanguage(language)) return foreground + code;
  const html = hljs.highlight(code, { language, ignoreIllegals: true }).value;
  const stack = [foreground];
  let out = foreground;
  const tokens = /<span class="([^"]+)">|<\/span>|&(?:amp|lt|gt|quot|#39);|[^<&]+/g;
  for (const [token, className] of html.matchAll(tokens)) {
    if (className) {
      const scopes = className.split(/\s+/).map(scope => scope.replace(/^hljs-/, ""));
      const color = style(scopes.join(".")) ?? scopes.map(style).find(Boolean) ?? stack.at(-1)!;
      stack.push(color);
      out += color;
    } else if (token === "</span>") {
      stack.pop();
      out += stack.at(-1) ?? foreground;
    } else {
      out += entities[token] ?? token;
    }
  }
  return out;
}
