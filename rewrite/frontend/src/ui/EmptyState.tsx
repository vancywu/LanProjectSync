import type { ReactNode } from "react";
import { makeStyles, mergeClasses, tokens } from "@/ui/fluent";

const useStyles = makeStyles({
  root: {
    display: "grid",
    placeItems: "center",
    gap: "8px",
    padding: "40px 24px",
    color: tokens.colorNeutralForeground3,
    textAlign: "center",
    borderRadius: "12px",
    border: "1px dashed " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1,
  },
  compact: { padding: "20px 16px", gap: "6px", border: "none", backgroundColor: "transparent" },
  icon: {
    width: "46px",
    height: "46px",
    borderRadius: "12px",
    backgroundColor: tokens.colorBrandBackground2,
    color: tokens.colorBrandForeground1,
    display: "grid",
    placeItems: "center",
    "& svg": { width: "24px", height: "24px" },
  },
  compactIcon: {
    width: "36px",
    height: "36px",
    borderRadius: "9px",
    backgroundColor: tokens.colorNeutralBackground3,
    color: tokens.colorNeutralForeground2,
    "& svg": { width: "18px", height: "18px" },
  },
  title: { color: tokens.colorNeutralForeground1, fontWeight: tokens.fontWeightSemibold, fontSize: tokens.fontSizeBase400, lineHeight: tokens.lineHeightBase400 },
  text: { fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200, maxWidth: "380px", color: tokens.colorNeutralForeground3 },
  action: { marginTop: "6px", display: "flex", gap: "8px", flexWrap: "wrap", justifyContent: "center" },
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
