import type { ReactNode } from "react";
import { makeStyles, mergeClasses, tokens } from "@/ui/fluent";

const useStyles = makeStyles({
  root: {
    display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(120px, 1fr))", gap: "1px",
    padding: "1px", border: "1px solid " + tokens.colorNeutralStroke3,
    borderRadius: tokens.borderRadiusMedium, overflow: "hidden", backgroundColor: tokens.colorNeutralStroke3,
  },
  item: { display: "grid", alignContent: "center", gap: "2px", minWidth: 0, minHeight: "58px", padding: "8px 12px", backgroundColor: tokens.colorNeutralBackground1 },
  compact: { minHeight: "50px", padding: "7px 10px" },
  label: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" },
  value: { color: tokens.colorNeutralForeground1, fontSize: tokens.fontSizeBase400, lineHeight: tokens.lineHeightBase400, fontWeight: tokens.fontWeightSemibold, fontVariantNumeric: "tabular-nums", whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" },
  compactValue: { fontSize: tokens.fontSizeBase300, lineHeight: tokens.lineHeightBase300 },
});

export interface MetricItem { key?: string; label: ReactNode; value: ReactNode }

export default function MetricStrip({ items, compact = false, className }: { items: MetricItem[]; compact?: boolean; className?: string }) {
  const styles = useStyles();
  return (
    <div className={mergeClasses(styles.root, className)}>
      {items.map((item, index) => (
        <div className={mergeClasses(styles.item, compact && styles.compact)} key={item.key || index}>
          <span className={styles.label}>{item.label}</span>
          <span className={mergeClasses(styles.value, compact && styles.compactValue)}>{item.value}</span>
        </div>
      ))}
    </div>
  );
}
