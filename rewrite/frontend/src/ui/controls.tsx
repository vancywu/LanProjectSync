import type { ComponentProps } from "react";
import {
  Badge as FluentBadge,
  Button as FluentButton,
  Checkbox as FluentCheckbox,
  Dropdown as FluentDropdown,
  Field as FluentField,
  Input as FluentInput,
  MessageBar as FluentMessageBar,
  ProgressBar as FluentProgressBar,
  Radio as FluentRadio,
  RadioGroup as FluentRadioGroup,
  Select as FluentSelect,
  Switch as FluentSwitch,
  Tab as FluentTab,
  TabList as FluentTabList,
  Textarea as FluentTextarea,
  makeStyles,
  mergeClasses,
  tokens,
} from "@fluentui/react-components";

const useStyles = makeStyles({
  button: {
    minWidth: "38px", minHeight: "38px", borderRadius: "10px",
    fontFamily: tokens.fontFamilyBase, fontSize: tokens.fontSizeBase300,
    lineHeight: tokens.lineHeightBase300, fontWeight: tokens.fontWeightSemibold,
    "& svg": { width: "18px", height: "18px" },
  },
  iconButton: { width: "36px", minWidth: "36px", paddingInline: 0 },
  windowControl: {
    width: "46px", minWidth: "46px", height: "100%", minHeight: 0, padding: 0,
    border: 0, borderRadius: 0, backgroundColor: "transparent", color: tokens.colorNeutralForeground2,
    "&:hover": { backgroundColor: tokens.colorNeutralBackground1Hover, color: tokens.colorNeutralForeground1 },
    "& svg": { width: "16px", height: "16px" },
  },
  windowClose: {
    "&:hover": { backgroundColor: tokens.colorPaletteRedBackground3, color: tokens.colorNeutralForegroundOnBrand },
  },
  input: {
    minHeight: "40px", borderRadius: 0,
    fontFamily: tokens.fontFamilyBase, fontSize: tokens.fontSizeBase300,
    lineHeight: tokens.lineHeightBase300,
  },
  select: {
    minHeight: "40px", borderRadius: 0,
    fontFamily: tokens.fontFamilyBase, fontSize: tokens.fontSizeBase300,
    lineHeight: tokens.lineHeightBase300,
  },
  dropdown: {
    minHeight: "40px", borderRadius: 0,
    fontFamily: tokens.fontFamilyBase, fontSize: tokens.fontSizeBase300,
    lineHeight: tokens.lineHeightBase300,
  },
  textarea: {
    borderRadius: 0, fontFamily: tokens.fontFamilyBase,
    fontSize: tokens.fontSizeBase300, lineHeight: tokens.lineHeightBase400,
  },
  badge: {
    borderRadius: tokens.borderRadiusCircular, fontFamily: tokens.fontFamilyBase,
    fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200,
    fontWeight: tokens.fontWeightSemibold, whiteSpace: "nowrap",
  },
  field: {
    display: "grid", gap: "6px", minWidth: 0,
    fontFamily: tokens.fontFamilyBase, fontSize: tokens.fontSizeBase300,
  },
  switch: { minHeight: "32px", fontFamily: tokens.fontFamilyBase, fontSize: tokens.fontSizeBase300 },
  checkbox: { minHeight: "28px", fontFamily: tokens.fontFamilyBase, fontSize: tokens.fontSizeBase300 },
  message: { borderRadius: tokens.borderRadiusMedium, fontFamily: tokens.fontFamilyBase, fontSize: tokens.fontSizeBase300 },
  progress: { borderRadius: tokens.borderRadiusCircular },
  radio: { minHeight: "28px", fontFamily: tokens.fontFamilyBase, fontSize: tokens.fontSizeBase300 },
  radioGroup: { display: "flex", gap: "12px", fontFamily: tokens.fontFamilyBase, fontSize: tokens.fontSizeBase300 },
  tabList: { fontFamily: tokens.fontFamilyBase },
  tab: { minHeight: "36px", fontFamily: tokens.fontFamilyBase, fontSize: tokens.fontSizeBase300 },
});

export function Button(props: ComponentProps<typeof FluentButton>) {
  const styles = useStyles();
  const iconOnly = !!props.icon && props.children == null;
  return (
    <FluentButton
      {...props}
      appearance={props.appearance ?? "secondary"}
      size={props.size ?? "medium"}
      className={mergeClasses(styles.button, iconOnly && styles.iconButton, props.className)}
    />
  );
}

export function WindowControl({ close, ...props }: ComponentProps<typeof FluentButton> & { close?: boolean }) {
  const styles = useStyles();
  return <FluentButton {...props} appearance="transparent" className={mergeClasses(styles.windowControl, close && styles.windowClose, props.className)} />;
}

export function Input(props: ComponentProps<typeof FluentInput>) {
  const styles = useStyles();
  return <FluentInput {...props} size={props.size ?? "medium"} className={mergeClasses(styles.input, props.className)} />;
}

export function Select(props: ComponentProps<typeof FluentSelect>) {
  const styles = useStyles();
  return <FluentSelect {...props} size={props.size ?? "medium"} className={mergeClasses(styles.select, props.className)} />;
}

export function Dropdown(props: ComponentProps<typeof FluentDropdown>) {
  const styles = useStyles();
  return <FluentDropdown {...props} size={props.size ?? "medium"} className={mergeClasses(styles.dropdown, props.className)} />;
}

export function Textarea(props: ComponentProps<typeof FluentTextarea>) {
  const styles = useStyles();
  return <FluentTextarea {...props} className={mergeClasses(styles.textarea, props.className)} />;
}

type AppBadgeProps = ComponentProps<typeof FluentBadge> & { density?: "roomy" | "compact" };

export function Badge({ density = "roomy", style, ...props }: AppBadgeProps) {
  const styles = useStyles();
  // Fluent's size class sets padding with the `padding` shorthand, which wins
  // over the logical padding rules from className in some render orders. Keep
  // capsule geometry on the root element so every shared Badge has the same
  // spacing; only the two numeric notification markers opt into compact mode.
  const geometry = density === "compact"
    ? { minHeight: "20px", padding: "1px 5px" }
    : { minHeight: "34px", padding: "5px 16px" };
  return (
    <FluentBadge
      {...props}
      appearance={props.appearance ?? "tint"}
      color={props.color ?? "subtle"}
      shape={props.shape ?? "rounded"}
      size={props.size ?? "small"}
      className={mergeClasses(styles.badge, props.className)}
      style={{ ...style, ...geometry, boxSizing: "border-box" }}
    />
  );
}

export function Field(props: ComponentProps<typeof FluentField>) {
  const styles = useStyles();
  return <FluentField {...props} className={mergeClasses(styles.field, props.className)} />;
}

export function Switch(props: ComponentProps<typeof FluentSwitch>) {
  const styles = useStyles();
  return <FluentSwitch {...props} className={mergeClasses(styles.switch, props.className)} />;
}

export function Checkbox(props: ComponentProps<typeof FluentCheckbox>) {
  const styles = useStyles();
  return <FluentCheckbox {...props} className={mergeClasses(styles.checkbox, props.className)} />;
}

export function Radio(props: ComponentProps<typeof FluentRadio>) {
  const styles = useStyles();
  return <FluentRadio {...props} className={mergeClasses(styles.radio, props.className)} />;
}

export function RadioGroup(props: ComponentProps<typeof FluentRadioGroup>) {
  const styles = useStyles();
  return <FluentRadioGroup {...props} className={mergeClasses(styles.radioGroup, props.className)} />;
}

export function MessageBar(props: ComponentProps<typeof FluentMessageBar>) {
  const styles = useStyles();
  return <FluentMessageBar {...props} className={mergeClasses(styles.message, props.className)} />;
}

export function ProgressBar(props: ComponentProps<typeof FluentProgressBar>) {
  const styles = useStyles();
  return <FluentProgressBar {...props} thickness={props.thickness ?? "medium"} className={mergeClasses(styles.progress, props.className)} />;
}

export function TabList(props: ComponentProps<typeof FluentTabList>) {
  const styles = useStyles();
  return <FluentTabList {...props} className={mergeClasses(styles.tabList, props.className)} />;
}

export function Tab(props: ComponentProps<typeof FluentTab>) {
  const styles = useStyles();
  return <FluentTab {...props} className={mergeClasses(styles.tab, props.className)} />;
}
