import type { ReactNode } from "react";
import { Badge, ProgressBar, makeStyles, mergeClasses, tokens } from "@fluentui/react-components";
import type { BadgeProps } from "@fluentui/react-components";

const useStyles = makeStyles({
  row: { display: "grid", gap: "6px", padding: "10px 0", borderBottom: "1px solid " + tokens.colorNeutralStroke3, ":last-child": { borderBottom: "none" } },
  head: { display: "flex", alignItems: "center", gap: "8px", minWidth: 0 },
  title: { flex: 1, minWidth: 0, fontWeight: tokens.fontWeightSemibold, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" },
  meta: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200 },
  actions: { display: "flex", alignItems: "center", gap: "6px", flexShrink: 0 },
});

interface Props {
  title: ReactNode;
  badge?: ReactNode;
  meta?: ReactNode;
  /** 0..1; omit to hide the progress bar. */
  value?: number;
  actions?: ReactNode;
  tone?: BadgeProps["color"];
  className?: string;
}

/** A transfer row shared by the network queue and the file task queue. */
export default function TaskRow({ title, badge, meta, value, actions, tone = "informative", className }: Props) {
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
    </div>
  );
}
