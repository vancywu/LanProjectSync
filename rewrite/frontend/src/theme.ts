import { createDarkTheme, createLightTheme } from "@fluentui/react-components";
import type { BrandVariants, Theme } from "@fluentui/react-components";

// Fluent 2 brand ramp (blue). Keeping the official ramp means every derived
// token — hover, pressed, selected, focus ring — stays contrast-correct.
export const brand: BrandVariants = {
  10: "#061724",
  20: "#082338",
  30: "#0A2E4A",
  40: "#0C3B5E",
  50: "#0E4873",
  60: "#115EA3",
  70: "#0F6CBD",
  80: "#2886DE",
  90: "#479EF5",
  100: "#62ABF5",
  110: "#77B7F7",
  120: "#96C6FA",
  130: "#B4D6FA",
  140: "#CFE4FA",
  150: "#EBF3FC",
  160: "#F5F9FD",
};

const fontFamilyBase = "'Segoe UI Variable Text', 'Segoe UI', 'Microsoft YaHei UI', 'Microsoft YaHei', system-ui, sans-serif";
const fontFamilyMonospace = "'Cascadia Code', 'Cascadia Mono', Consolas, 'Microsoft YaHei UI', monospace";

export const lightTheme: Theme = {
  ...createLightTheme(brand),
  // Fluent's default brand 80 is too light for white button labels (3.8:1).
  // Step one stop darker so primary buttons and links clear WCAG AA.
  colorBrandBackground: brand[70],
  colorBrandBackgroundHover: brand[60],
  colorBrandBackgroundPressed: brand[50],
  colorBrandForeground1: brand[70],
  colorBrandForeground2: brand[60],
  // Decorative strokes stay just visible instead of drawing hard gray cages
  // around every card and toolbar. Controls still use stroke1 (>=1.4:1).
  fontSizeBase100: "11px",
  lineHeightBase100: "15px",
  fontSizeBase200: "13px",
  lineHeightBase200: "18px",
  fontSizeBase300: "15px",
  lineHeightBase300: "22px",
  fontSizeBase400: "17px",
  lineHeightBase400: "24px",
  fontSizeBase500: "21px",
  lineHeightBase500: "30px",
  fontSizeBase600: "28px",
  lineHeightBase600: "36px",
  colorNeutralForeground1: "#2B2B2B",
  colorNeutralForeground2: "#4D4D4D",
  colorNeutralForeground3: "#6B6B6B",
  colorNeutralStroke1: "#D8D8D8",
  colorNeutralStroke2: "#E7E7E7",
  colorNeutralStroke3: "#F1F1F1",
  fontFamilyBase,
  fontFamilyMonospace,
};

export const darkTheme: Theme = {
  ...createDarkTheme(brand),
  colorBrandBackground: brand[70],
  colorBrandBackgroundHover: brand[60],
  colorBrandBackgroundPressed: brand[50],
  colorBrandForeground1: brand[100],
  fontSizeBase100: "11px",
  lineHeightBase100: "15px",
  fontSizeBase200: "13px",
  lineHeightBase200: "18px",
  fontSizeBase300: "15px",
  lineHeightBase300: "22px",
  fontSizeBase400: "17px",
  lineHeightBase400: "24px",
  fontSizeBase500: "21px",
  lineHeightBase500: "30px",
  fontSizeBase600: "28px",
  lineHeightBase600: "36px",
  colorNeutralForeground1: "#E6E6E6",
  colorNeutralForeground2: "#C8C8C8",
  colorNeutralForeground3: "#A6A6A6",
  colorNeutralStroke1: "#444444",
  colorNeutralStroke2: "#303030",
  colorNeutralStroke3: "#262626",
  fontFamilyBase,
  fontFamilyMonospace,
};