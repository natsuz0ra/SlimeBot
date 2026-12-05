import assert from "node:assert/strict";
import test from "node:test";
import {
	MCP_TEMPLATE_COLORS,
	MCP_TEMPLATE_TITLE_GAP_LINES,
	MCPTemplatePicker,
} from "./MCPTemplatePicker";
import { MCP_TEMPLATES } from "../types";

test("MCP template picker keeps the three transport templates", () => {
	assert.deepEqual(
		MCP_TEMPLATES.map((tpl) => tpl.kind),
		["stdio", "sse", "streamable_http"],
	);
});

test("MCP template picker leaves a single title gap", () => {
	assert.equal(MCP_TEMPLATE_TITLE_GAP_LINES, 1);
});

test("MCP template picker leaves keyboard guidance to the app footer", () => {
	assert.doesNotMatch(JSON.stringify(MCPTemplatePicker({ cursor: 0 })), /↑↓ navigate|Enter select|Esc cancel/);
});

test("MCP template picker palette separates selected and idle items", () => {
	assert.notEqual(MCP_TEMPLATE_COLORS.selectedTitle, MCP_TEMPLATE_COLORS.idleTitle);
	assert.notEqual(MCP_TEMPLATE_COLORS.cursor, MCP_TEMPLATE_COLORS.idleCursor);
});
