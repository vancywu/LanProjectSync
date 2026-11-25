import type { ReactNode } from "react";
import { makeStyles, mergeClasses, tokens } from "@/ui/fluent";

const useStyles = makeStyles({
  root: {
    display: "grid",
    gridTemplateColumns: "repeat(auto-fit, minmax(150px, 1fr))",
    gap: "12px",
  },
  compactGrid: {
    gridTemplateColumns: "repeat(auto-fit, minmax(112px, 1fr))",
    gap: "8px",
  },
  item: {
    position: "relative",
    display: "grid",
    alignContent: "center",
    gap: "4px",
    minWidth: 0,
    minHeight: "68px",
    padding: "12px 16px",
    border: "1px solid " + tokens.colorNeutralStroke2,
    borderRadius: "12px",
    backgroundColor: tokens.colorNeutralBackground1,
    boxShadow: "0 1px 2px rgba(15, 23, 42, 0.03)",
  },
  compact: {
    minHeight: "52px",
    padding: "8px 12px",
    borderRadius: "10px",
    backgroundColor: tokens.colorNeutralBackground2,
    boxShadow: "none",
  },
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
    fontSize: "20px",
    lineHeight: "26px",
    fontWeight: tokens.fontWeightSemibold,
    fontVariantNumeric: "tabular-nums",
    letterSpacing: "-0.01em",
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
  },
  compactValue: {
    fontSize: "15px",
    lineHeight: "20px",
  },
});

export interface MetricItem { key?: string; label: ReactNode; value: ReactNode }

export default function MetricStrip({ items, compact = false, className }: { items: MetricItem[]; compact?: boolean; className?: string }) {
  const styles = useStyles();
  return (
    <div className={mergeClasses(styles.root, compact && styles.compactGrid, className)}>
      {items.map((item, index) => (
        <div className={mergeClasses(styles.item, compact && styles.compact)} key={item.key || index}>
          <span className={styles.label}>{item.label}</span>
          <span className={mergeClasses(styles.value, compact && styles.compactValue)}>{item.value}</span>
        </div>
      ))}
    </div>
  );
}
