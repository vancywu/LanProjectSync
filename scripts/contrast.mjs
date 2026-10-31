#!/usr/bin/env node
// Contrast gate for the Fluent 2 theme. Instead of duplicating palette values,
// this reads the real brand ramp from src/theme.ts and asks Fluent for the same
// light/dark theme objects the app uses, then checks semantic text pairs.
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";
import { createRequire } from "node:module";

const here = dirname(fileURLToPath(import.meta.url));
const require = createRequire(join(here, "..", "rewrite", "frontend", "package.json"));
const { createLightTheme, createDarkTheme } = require("@fluentui/react-components");
const source = readFileSync(join(here, "..", "rewrite", "frontend", "src", "theme.ts"), "utf8");
const rampBlock = source.match(/export const brand: BrandVariants = \{([\s\S]*?)\};/);
if (!rampBlock) throw new Error("cannot find brand ramp in src/theme.ts");
const brand = {};
for (const match of rampBlock[1].matchAll(/(\d+):\s*"(#[0-9a-fA-F]{6})"/g)) brand[Number(match[1])] = match[2];
if (Object.keys(brand).length !== 16) throw new Error("brand ramp must have 16 stops, got " + Object.keys(brand).length);

const light = createLightTheme(brand);
const dark = createDarkTheme(brand);
// Keep these overrides in sync with src/theme.ts: Fluent's stock brand 80 is
// 3.8:1 against white, so the app steps one stop darker for AA buttons/links.
Object.assign(light, {
  colorBrandBackground: brand[70], colorBrandBackgroundHover: brand[60], colorBrandBackgroundPressed: brand[50],
  colorBrandForeground1: brand[60], colorBrandForeground2: brand[50],
  colorNeutralForeground1: "#2B2B2B", colorNeutralForeground2: "#4D4D4D", colorNeutralForeground3: "#6B6B6B",
  colorNeutralStroke1: "#D8D8D8", colorNeutralStroke2: "#E7E7E7", colorNeutralStroke3: "#F1F1F1",
});
Object.assign(dark, {
  colorBrandBackground: brand[70], colorBrandBackgroundHover: brand[60], colorBrandBackgroundPressed: brand[50],
  colorBrandForeground1: brand[100],
  colorNeutralForeground1: "#E6E6E6", colorNeutralForeground2: "#C8C8C8", colorNeutralForeground3: "#A6A6A6",
  colorNeutralStroke1: "#444444", colorNeutralStroke2: "#303030", colorNeutralStroke3: "#262626",
});
const themes = { light, dark };
const pairs = [
  ["body text", "colorNeutralForeground1", "colorNeutralBackground1", 4.5],
  ["body on card", "colorNeutralForeground1", "colorNeutralBackground2", 4.5],
  ["secondary text", "colorNeutralForeground2", "colorNeutralBackground1", 4.5],
  ["secondary on card", "colorNeutralForeground2", "colorNeutralBackground2", 4.5],
  ["tertiary text", "colorNeutralForeground3", "colorNeutralBackground1", 3],
  ["brand text", "colorBrandForeground1", "colorNeutralBackground1", 4.5],
  ["brand label", "colorBrandForeground1", "colorBrandBackground2", 4.5],
  ["text on brand", "colorNeutralForegroundOnBrand", "colorBrandBackground", 4.5],
  ["text on brand hover", "colorNeutralForegroundOnBrand", "colorBrandBackgroundHover", 4.5],
  ["danger text", "colorPaletteRedForeground1", "colorNeutralBackground1", 4.5],
  ["danger on tint", "colorPaletteRedForeground1", "colorPaletteRedBackground1", 4.5],
  ["success on tint", "colorPaletteGreenForeground1", "colorPaletteGreenBackground1", 4.5],
  ["warning on tint", "colorPaletteDarkOrangeForeground1", "colorPaletteDarkOrangeBackground1", 4.5],
  ["stroke vs canvas", "colorNeutralStroke1", "colorNeutralBackground1", 1.4],
];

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

let failed = 0;
for (const [name, theme] of Object.entries(themes)) {
  for (const [label, fg, bg, min] of pairs) {
    const foreground = theme[fg], background = theme[bg];
    if (!foreground || !background || !/^#[0-9a-fA-F]{6}$/.test(foreground) || !/^#[0-9a-fA-F]{6}$/.test(background)) {
      failed++;
      console.log("FAIL " + name + " " + label + " (non-hex token)");
      continue;
    }
    const value = ratio(foreground, background);
    const ok = value + 1e-9 >= min;
    if (!ok) failed++;
    console.log((ok ? "ok  " : "FAIL") + " " + name.padEnd(5) + " " + label.padEnd(22) + " " + value.toFixed(2) + ":1 (min " + min + ")");
  }
}
if (failed) {
  console.error(failed + " contrast pair(s) below target");
  process.exit(1);
}
console.log("all Fluent theme contrast pairs pass");
