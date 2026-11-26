import type { ReactNode } from "react";
import { makeStyles, mergeClasses, tokens } from "@/ui/fluent";

const useStyles = makeStyles({
  root: {
    display: "grid",
    gridTemplateColumns: "repeat(auto-fit, minmax(156px, 1fr))",
    gap: "10px",
  },
  compactGrid: {
    gridTemplateColumns: "repeat(auto-fit, minmax(112px, 1fr))",
    gap: "8px",
  },
  item: {
    position: "relative",
    display: "flex",
    alignItems: "center",
    gap: "12px",
    minWidth: 0,
    minHeight: "58px",
    padding: "10px 14px",
    border: "1px solid " + tokens.colorNeutralStroke2,
    borderRadius: "10px",
    backgroundColor: tokens.colorNeutralBackground1,
    boxShadow: "0 1px 2px rgba(15, 23, 42, 0.03)",
    transitionProperty: "border-color, background-color",
    transitionDuration: "130ms",
  },
  clickable: {
    cursor: "pointer",
    textAlign: "left",
    ":hover": {
      border: "1px solid " + tokens.colorBrandStroke2,
      backgroundColor: tokens.colorNeutralBackground1Hover,
    },
  },
  compact: {
    minHeight: "46px",
    padding: "8px 11px",
    borderRadius: "8px",
    backgroundColor: tokens.colorNeutralBackground2,
    boxShadow: "none",
  },
  iconBox: {
    width: "32px",
    height: "32px",
    borderRadius: "8px",
    display: "grid",
    placeItems: "center",
    backgroundColor: tokens.colorBrandBackground2,
    color: tokens.colorBrandForeground1,
    flexShrink: 0,
    "& svg": { width: "17px", height: "17px" },
  },
  copy: { display: "grid", gap: "2px", minWidth: 0, flex: 1 },
  label: {
    color: tokens.colorNeutralForeground3,
    fontSize: tokens.fontSizeBase200,
    lineHeight: tokens.lineHeightBase200,
    fontWeight: tokens.fontWeightSemibold,
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
  },
  value: {
    color: tokens.colorNeutralForeground1,
    fontSize: tokens.fontSizeBase500,
    lineHeight: tokens.lineHeightBase500,
    fontWeight: tokens.fontWeightSemibold,
    fontVariantNumeric: "tabular-nums",
    letterSpacing: "-0.01em",
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
  },
  compactValue: {
    fontSize: tokens.fontSizeBase400,
    lineHeight: tokens.lineHeightBase400,
  },
  hint: {
    color: tokens.colorNeutralForeground3,
    fontSize: tokens.fontSizeBase100,
    lineHeight: tokens.lineHeightBase100,
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
  },
});

export interface MetricItem {
  key?: string;
  label: ReactNode;
  value: ReactNode;
  icon?: ReactNode;
  hint?: ReactNode;
  onClick?: () => void;
}

export default function MetricStrip({ items, compact = false, className }: { items: MetricItem[]; compact?: boolean; className?: string }) {
  const styles = useStyles();
  return (
    <div className={mergeClasses(styles.root, compact && styles.compactGrid, className)}>
      {items.map((item, index) => {
        const Tag = item.onClick ? "button" : "div";
        return (
          <Tag
            type={item.onClick ? "button" : undefined}
            onClick={item.onClick}
            className={mergeClasses(styles.item, compact && styles.compact, item.onClick && styles.clickable)}
            key={item.key || index}
          >
            {item.icon ? <span className={styles.iconBox}>{item.icon}</span> : null}
            <span className={styles.copy}>
              <span className={styles.label}>{item.label}</span>
              <span className={mergeClasses(styles.value, compact && styles.compactValue)}>{item.value}</span>
              {item.hint ? <span className={styles.hint}>{item.hint}</span> : null}
            </span>
          </Tag>
        );
      })}
    </div>
  );
}
