#!/usr/bin/env node
// Contrast gate for the Fluent token layer. Fails the build when a semantic
// pair drops below WCAG AA so a palette edit cannot silently hurt readability.
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";

const here = dirname(fileURLToPath(import.meta.url));
const css = readFileSync(join(here, "..", "rewrite", "frontend", "src", "theme", "fluent", "tokens.css"), "utf8");

function block(selector) {
  const start = css.indexOf(selector);
  if (start < 0) throw new Error("missing token block: " + selector);
  const open = css.indexOf("{", start);
  const close = css.indexOf("}", open);
  return css.slice(open + 1, close);
}

function tokens(text) {
  const map = new Map();
  for (const match of text.matchAll(/--([a-z0-9-]+):\s*(#[0-9a-fA-F]{6})/g)) map.set(match[1], match[2]);
  return map;
}

function channel(value) {
  const v = parseInt(value, 16) / 255;
  return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
}

function luminance(hex) {
  return 0.2126 * channel(hex.slice(1, 3)) + 0.7152 * channel(hex.slice(3, 5)) + 0.0722 * channel(hex.slice(5, 7));
}

function ratio(a, b) {
  const [x, y] = [luminance(a), luminance(b)].sort((m, n) => n - m);
  return (x + 0.05) / (y + 0.05);
}

const themes = { light: tokens(block(":root {")), dark: tokens(block(".dark {")) };
const pairs = [
  ["body text", "slate-12", "slate-1", 4.5],
  ["secondary text", "slate-11", "slate-1", 4.5],
  ["secondary on card", "slate-11", "slate-2", 4.5],
  ["caption text", "slate-10", "slate-1", 3],
  ["brand text", "blue-11", "slate-1", 4.5],
  ["brand label", "blue-11", "blue-3", 4.5],
  ["danger text", "red-11", "slate-1", 4.5],
  ["warning text", "amber-11", "slate-1", 4.5],
  ["success text", "green-9", "slate-1", 3],
  ["icon", "slate-9", "slate-1", 3],
];
const onBrand = { light: "#ffffff", dark: "#ffffff" };
let failed = 0;
for (const [theme, map] of Object.entries(themes)) {
  for (const [label, fg, bg, min] of pairs) {
    const foreground = map.get(fg), background = map.get(bg);
    if (!foreground || !background) throw new Error(`${theme}: missing ${fg}/${bg}`);
    const value = ratio(foreground, background);
    const ok = value + 1e-9 >= min;
    if (!ok) failed++;
    console.log(`${ok ? "ok  " : "FAIL"} ${theme.padEnd(5)} ${label.padEnd(20)} ${value.toFixed(2)}:1 (min ${min})`);
  }
  const brand = map.get("blue-9");
  const value = ratio(onBrand[theme], brand);
  const ok = value + 1e-9 >= 4.5;
  if (!ok) failed++;
  console.log(`${ok ? "ok  " : "FAIL"} ${theme.padEnd(5)} ${"text on brand".padEnd(20)} ${value.toFixed(2)}:1 (min 4.5)`);
}
if (failed) {
  console.error(`${failed} contrast pair(s) below WCAG AA`);
  process.exit(1);
}
console.log("all contrast pairs pass");