import type { ReactNode } from "react";
import { makeStyles, mergeClasses, tokens } from "@/ui/fluent";

const useStyles = makeStyles({
  root: {
    display: "grid", placeItems: "center", gap: "10px", padding: "48px 24px",
    color: tokens.colorNeutralForeground3, textAlign: "center",
    borderRadius: "14px",
    border: "1px dashed " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1,
  },
  compact: { padding: "24px 16px", gap: "8px", border: "none", backgroundColor: "transparent" },
  icon: {
    width: "52px", height: "52px", borderRadius: "14px",
    backgroundColor: tokens.colorBrandBackground2, color: tokens.colorBrandForeground1,
    display: "grid", placeItems: "center",
    "& svg": { width: "26px", height: "26px" },
  },
  compactIcon: {
    width: "40px", height: "40px", borderRadius: "10px",
    backgroundColor: tokens.colorNeutralBackground3, color: tokens.colorNeutralForeground2,
    "& svg": { width: "20px", height: "20px" },
  },
  title: { color: tokens.colorNeutralForeground1, fontWeight: tokens.fontWeightSemibold, fontSize: "15px", lineHeight: "22px" },
  text: { fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200, maxWidth: "380px", color: tokens.colorNeutralForeground3 },
  action: { marginTop: "4px" },
});

interface Props {
  icon?: ReactNode;
  title: ReactNode;
  text?: ReactNode;
  action?: ReactNode;
  compact?: boolean;
  className?: string;
}

export default function EmptyState({ icon, title, text, action, compact, className }: Props) {
  const styles = useStyles();
  return (
    <div className={mergeClasses(styles.root, compact && styles.compact, className)}>
      {icon ? <span className={mergeClasses(styles.icon, compact && styles.compactIcon)}>{icon}</span> : null}
      <span className={styles.title}>{title}</span>
      {text ? <span className={styles.text}>{text}</span> : null}
      {action ? <span className={styles.action}>{action}</span> : null}
    </div>
  );
}
