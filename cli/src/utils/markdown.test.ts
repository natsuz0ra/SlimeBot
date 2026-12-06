import chalk from "chalk";
import { stringWidth } from "./stringWidth.js";
import assert from "node:assert/strict";
import test from "node:test";
import { renderMarkdownLines } from "./markdownRenderer.js";

const renderMarkdown = (input: string, width: number) => renderMarkdownLines(input, width).join("\n");

function stripAnsi(text: string): string {
  // eslint-disable-next-line no-control-regex
  return text.replace(/\x1b\[[0-9;]*m/g, "");
}

test("renderMarkdown formats headings/strong/list without raw markdown markers", () => {
  const input = "# Title\n\n**Bold** text\n\n- item1\n- item2";
  const output = renderMarkdown(input, 80);
  const plain = stripAnsi(output);

  assert.equal(plain.includes("# "), false);
  assert.equal(plain.includes("**"), false);
  assert.equal(plain.includes("- item1"), true);
  assert.equal(plain.includes("- item2"), true);
});

test("renderMarkdown keeps ordered list and blockquote readable", () => {
  const input = "1. first\n2. second\n\n> quote";
  const output = stripAnsi(renderMarkdown(input, 80));

  assert.equal(output.includes("1. first"), true);
  assert.equal(output.includes("2. second"), true);
  assert.equal(output.includes("│ quote"), true);
});

test("renderMarkdown keeps heading separated from paragraph", () => {
  const input = "Paragraph before heading.\n\n## Recommended";
  const output = stripAnsi(renderMarkdown(input, 80));

  assert.equal(output.includes("Recommended"), true);
  assert.equal(output.includes("Paragraph before heading."), true);
});

test("late Markdown fences retain language framing and highlighted code within the width", () => {
  const previous = chalk.level;
  chalk.level = 3;
  try {
    const fence = String.fromCharCode(96).repeat(3);
    const source = "a".repeat(540) + "\n\n" + fence + "typescript\n  const price = 1234567890;\n" + fence;
    const lines = renderMarkdownLines(source, 24);
    const output = stripAnsi(lines.join("\n"));
    assert.match(output, /┌ typescript\n│   const price =/);
    assert.match(output, /│ .*890;/);
    assert.ok(lines.some(line => line.includes("\x1b[38;5;132m") && line.includes("const")));
    assert.ok(lines.every(line => stringWidth(line) <= 24));
    assert.ok(!output.includes(fence));
  } finally {
    chalk.level = previous;
  }
});

test("Markdown preserves strikethrough, task checkboxes, rules, and link destinations", () => {
  const previous = chalk.level;
  chalk.level = 2;
  try {
    const source = "x".repeat(510) + " ~~retired~~\n\n---\n\n- [x] done\n- [ ] open\n\n[Docs](https://example.com/docs)";
    const lines = renderMarkdownLines(source, 80);
    assert.match(lines.join("\n"), /\x1b\[9mretired\x1b\[29m/);
    const plain = stripAnsi(lines.join("\n"));
    assert.match(plain, /─{8,}/);
    assert.match(plain, /- \[x\] done\n- \[ \] open/);
    assert.match(plain, /Docs \(https:\/\/example\.com\/docs\)/);
  } finally {
    chalk.level = previous;
  }
});
