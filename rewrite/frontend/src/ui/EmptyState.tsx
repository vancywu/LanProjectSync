import type { ReactNode } from "react";
import { makeStyles, mergeClasses, tokens } from "@fluentui/react-components";

const useStyles = makeStyles({
  root: { display: "grid", placeItems: "center", gap: "8px", padding: "44px 20px", color: tokens.colorNeutralForeground3, textAlign: "center" },
  compact: { padding: "24px 16px", gap: "6px" },
  icon: { color: tokens.colorNeutralForeground4, display: "grid", placeItems: "center" },
  title: { color: tokens.colorNeutralForeground1, fontWeight: tokens.fontWeightSemibold, fontSize: tokens.fontSizeBase300, lineHeight: tokens.lineHeightBase300 },
  text: { fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200, maxWidth: "360px" },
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
      {icon ? <span className={styles.icon}>{icon}</span> : null}
      <span className={styles.title}>{title}</span>
      {text ? <span className={styles.text}>{text}</span> : null}
      {action ? <span className={styles.action}>{action}</span> : null}
    </div>
  );
}
