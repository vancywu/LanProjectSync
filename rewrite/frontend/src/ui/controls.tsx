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
    minWidth: "36px", minHeight: "36px", borderRadius: "9px",
    fontFamily: tokens.fontFamilyBase, fontSize: tokens.fontSizeBase300,
    lineHeight: tokens.lineHeightBase300, fontWeight: tokens.fontWeightSemibold,
    transitionProperty: "background-color, border-color, box-shadow, color",
    transitionDuration: "140ms", transitionTimingFunction: "cubic-bezier(0.2, 0.8, 0.2, 1)",
    "& svg": { width: "18px", height: "18px" },
  },
  buttonSmall: {
    minWidth: "30px", minHeight: "30px", borderRadius: "8px",
    fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200,
    "& svg": { width: "16px", height: "16px" },
  },
  buttonPrimary: {
    boxShadow: "var(--gs-primary-shadow)",
  },
  iconButton: { width: "34px", minWidth: "34px", paddingInline: 0 },
  iconButtonSmall: { width: "30px", minWidth: "30px", minHeight: "30px", paddingInline: 0 },
  windowControl: {
    width: "46px", minWidth: "46px", height: "100%", minHeight: 0, padding: 0,
    border: 0, borderRadius: 0, backgroundColor: "transparent", color: tokens.colorNeutralForeground2,
    transitionProperty: "background-color, color", transitionDuration: "120ms",
    "&:hover": { backgroundColor: tokens.colorNeutralBackground3, color: tokens.colorNeutralForeground1 },
    "& svg": { width: "15px", height: "15px" },
  },
  windowClose: {
    "&:hover": { backgroundColor: tokens.colorPaletteRedBackground3, color: tokens.colorNeutralForegroundOnBrand },
  },
  input: {
    minHeight: "38px", borderRadius: "9px",
    backgroundColor: tokens.colorNeutralBackground1,
    fontFamily: tokens.fontFamilyBase, fontSize: tokens.fontSizeBase300,
    lineHeight: tokens.lineHeightBase300,
  },
  select: {
    fontFamily: tokens.fontFamilyBase, fontSize: tokens.fontSizeBase300,
    lineHeight: tokens.lineHeightBase300,
    "& .fui-Select__select": {
      minHeight: "38px", borderRadius: "9px",
      backgroundColor: tokens.colorNeutralBackground1,
      border: "1px solid " + tokens.colorNeutralStroke1,
    },
  },
  dropdown: {
    minHeight: "38px", borderRadius: "9px",
    backgroundColor: tokens.colorNeutralBackground1,
    fontFamily: tokens.fontFamilyBase, fontSize: tokens.fontSizeBase300,
    lineHeight: tokens.lineHeightBase300,
  },
  textarea: {
    borderRadius: "9px",
    backgroundColor: tokens.colorNeutralBackground1,
    fontFamily: tokens.fontFamilyBase,
    fontSize: tokens.fontSizeBase300, lineHeight: tokens.lineHeightBase400,
  },
  badge: {
    borderRadius: tokens.borderRadiusCircular, fontFamily: tokens.fontFamilyBase,
    fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200,
    fontWeight: tokens.fontWeightSemibold, whiteSpace: "nowrap",
  },
  field: {
    display: "grid", gap: "6px", minWidth: 0,
    fontFamily: tokens.fontFamilyBase, fontSize: tokens.fontSizeBase200,
    "& > label": { fontWeight: tokens.fontWeightSemibold, color: tokens.colorNeutralForeground2 },
  },
  switch: { minHeight: "32px", fontFamily: tokens.fontFamilyBase, fontSize: tokens.fontSizeBase300 },
  checkbox: { minHeight: "28px", fontFamily: tokens.fontFamilyBase, fontSize: tokens.fontSizeBase300 },
  message: { borderRadius: "10px", fontFamily: tokens.fontFamilyBase, fontSize: tokens.fontSizeBase300 },
  progress: { borderRadius: tokens.borderRadiusCircular },
  radio: { minHeight: "28px", fontFamily: tokens.fontFamilyBase, fontSize: tokens.fontSizeBase300 },
  radioGroup: { display: "flex", gap: "12px", fontFamily: tokens.fontFamilyBase, fontSize: tokens.fontSizeBase300 },
  tabList: {
    fontFamily: tokens.fontFamilyBase,
    padding: "3px",
    borderRadius: "10px",
    backgroundColor: tokens.colorNeutralBackground3,
    gap: "2px",
  },
  tab: {
    minHeight: "32px",
    paddingInline: "12px",
    borderRadius: "8px",
    fontFamily: tokens.fontFamilyBase,
    fontSize: tokens.fontSizeBase200,
    fontWeight: tokens.fontWeightSemibold,
    "&[aria-selected='true']": {
      backgroundColor: tokens.colorNeutralBackground1,
      boxShadow: "0 1px 2px rgba(15, 23, 42, 0.08)",
      color: tokens.colorNeutralForeground1,
    },
    "&[aria-selected='true']::after": { display: "none" },
  },
});

export function Button(props: ComponentProps<typeof FluentButton>) {
  const styles = useStyles();
  const iconOnly = !!props.icon && props.children == null;
  const small = props.size === "small";
  return (
    <FluentButton
      {...props}
      appearance={props.appearance ?? "secondary"}
      size={props.size ?? "medium"}
      className={mergeClasses(
        styles.button,
        small && styles.buttonSmall,
        props.appearance === "primary" && styles.buttonPrimary,
        iconOnly && (small ? styles.iconButtonSmall : styles.iconButton),
        props.className,
      )}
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
  const geometry = density === "compact"
    ? { minHeight: "19px", padding: "1px 6px", fontSize: "11px", lineHeight: "15px" }
    : { minHeight: "24px", padding: "2px 10px", fontSize: "12px", lineHeight: "18px" };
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
