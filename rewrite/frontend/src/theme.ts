import { createDarkTheme, createLightTheme } from "@/ui/fluent";
import type { BrandVariants, Theme } from "@/ui/fluent";

// Windows 11 Mica-inspired Cobalt-Azure brand ramp and layered desktop surfaces.
export const brand: BrandVariants = {
  10: "#06142E",
  20: "#09204A",
  30: "#0D2F6D",
  40: "#103D8C",
  50: "#1249A8",
  60: "#1453BF",
  70: "#1860D8",
  80: "#357DF4",
  90: "#5999F8",
  100: "#80B5FA",
  110: "#A0CAFC",
  120: "#BEDCFD",
  130: "#D7EAFE",
  140: "#E8F2FE",
  150: "#F0F6FF",
  160: "#F7FAFF",
};

export const FONT_FAMILY_UI = "'Microsoft YaHei UI', 'Segoe UI Variable Text', 'Segoe UI', 'Microsoft YaHei', system-ui, sans-serif";
export const FONT_FAMILY_MONO = "'Cascadia Mono', Consolas, 'Microsoft YaHei UI', monospace";

const typography = {
  fontFamilyBase: FONT_FAMILY_UI,
  fontFamilyNumeric: FONT_FAMILY_UI,
  fontFamilyMonospace: FONT_FAMILY_MONO,
  fontSizeBase100: "13px",
  lineHeightBase100: "18px",
  fontSizeBase200: "14px",
  lineHeightBase200: "20px",
  fontSizeBase300: "15px",
  lineHeightBase300: "22px",
  fontSizeBase400: "17px",
  lineHeightBase400: "24px",
  fontSizeBase500: "22px",
  lineHeightBase500: "30px",
  fontSizeBase600: "26px",
  lineHeightBase600: "36px",
} as const;

export const lightTheme: Theme = {
  ...createLightTheme(brand),
  ...typography,
  colorBrandBackground: brand[70],
  colorBrandBackgroundHover: brand[60],
  colorBrandBackgroundPressed: brand[50],
  colorBrandForeground1: brand[60],
  colorBrandForeground2: brand[50],
  colorNeutralBackground1: "#FFFFFF",
  colorNeutralBackground1Hover: "#F7F9FC",
  colorNeutralBackground1Pressed: "#EFF3F9",
  colorNeutralBackground2: "#F3F5F9",
  colorNeutralBackground3: "#EAEFF6",
  colorNeutralBackground4: "#E0E7F1",
  colorNeutralBackground5: "#D3DCE8",
  colorNeutralForeground1: "#111827",
  colorNeutralForeground2: "#475569",
  colorNeutralForeground3: "#64748B",
  colorNeutralStroke1: "#B8C4D4",
  colorNeutralStroke2: "#E2E8F0",
  colorNeutralStroke3: "#EEF2F7",
};

export const darkTheme: Theme = {
  ...createDarkTheme(brand),
  ...typography,
  colorBrandBackground: brand[70],
  colorBrandBackgroundHover: brand[60],
  colorBrandBackgroundPressed: brand[50],
  colorBrandForeground1: brand[100],
  colorBrandForeground2: brand[90],
  colorNeutralBackground1: "#1C2330",
  colorNeutralBackground1Hover: "#242D3D",
  colorNeutralBackground1Pressed: "#2C374A",
  colorNeutralBackground2: "#121720",
  colorNeutralBackground3: "#232B3A",
  colorNeutralBackground4: "#2B3547",
  colorNeutralBackground5: "#364257",
  colorNeutralForeground1: "#F1F5F9",
  colorNeutralForeground2: "#CBD5E1",
  colorNeutralForeground3: "#94A3B8",
  colorNeutralStroke1: "#526075",
  colorNeutralStroke2: "#2C3648",
  colorNeutralStroke3: "#222B3A",
};
