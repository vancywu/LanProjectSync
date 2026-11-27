import type { ReactNode } from "react";
import { Badge, ProgressBar, makeStyles, mergeClasses, tokens } from "@/ui/fluent";
import type { BadgeProps } from "@/ui/fluent";

const useStyles = makeStyles({
  row: {
    display: "grid", gap: "6px", padding: "10px 12px",
    borderRadius: "8px",
    border: "1px solid " + tokens.colorNeutralStroke3,
    backgroundColor: tokens.colorNeutralBackground2,
  },
  head: { display: "flex", alignItems: "center", gap: "8px", minWidth: 0 },
  title: { flex: 1, minWidth: 0, fontWeight: tokens.fontWeightSemibold, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" },
  meta: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200 },
  actions: { display: "flex", alignItems: "center", gap: "6px", flexShrink: 0 },
});

interface Props {
  title: ReactNode;
  badge?: ReactNode;
  meta?: ReactNode;
  value?: number;
  actions?: ReactNode;
  details?: ReactNode;
  tone?: BadgeProps["color"];
  className?: string;
}

export default function TaskRow({ title, badge, meta, value, actions, details, tone = "informative", className }: Props) {
  const styles = useStyles();
  return (
    <div className={mergeClasses(styles.row, className)}>
      <div className={styles.head}>
        <span className={styles.title}>{title}</span>
        {badge ? <Badge size="small" appearance="tint" color={tone}>{badge}</Badge> : null}
        {actions ? <div className={styles.actions}>{actions}</div> : null}
      </div>
      {value === undefined ? null : <ProgressBar value={Math.max(0, Math.min(1, value))} thickness="medium" />}
      {meta ? <span className={styles.meta}>{meta}</span> : null}
      {details}
    </div>
  );
}
