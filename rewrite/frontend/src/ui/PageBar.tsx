import type { ReactNode } from "react";
import { makeStyles, mergeClasses, tokens } from "@fluentui/react-components";

const useStyles = makeStyles({
  root: {
    display: "flex", alignItems: "center", gap: "10px", minHeight: "52px", flexShrink: 0,
    padding: "8px 14px 8px 16px", flexWrap: "wrap",
    borderBottom: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1,
  },
  icon: { display: "grid", placeItems: "center", color: tokens.colorNeutralForeground2, flexShrink: 0 },
  copy: { display: "grid", gap: "1px", minWidth: 0 },
  titleRow: { display: "flex", alignItems: "center", gap: "8px", minWidth: 0 },
  title: {
    margin: 0, fontSize: "18px", lineHeight: "24px",
    fontWeight: tokens.fontWeightSemibold, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis",
  },
  meta: {
    color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200,
    whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis",
  },
  grow: { flex: 1, minWidth: "8px" },
  actions: { display: "flex", alignItems: "center", gap: "6px", flexWrap: "wrap", justifyContent: "flex-end" },
});

interface Props {
  title: ReactNode;
  icon?: ReactNode;
  badge?: ReactNode;
  meta?: ReactNode;
  actions?: ReactNode;
  children?: ReactNode;
  className?: string;
}

/** Header bar for immersive workspaces (files, terminal, assistant). */
export default function PageBar({ title, icon, badge, meta, actions, children, className }: Props) {
  const styles = useStyles();
  return (
    <header className={mergeClasses(styles.root, className)}>
      {icon ? <span className={styles.icon}>{icon}</span> : null}
      <div className={styles.copy}>
        <div className={styles.titleRow}>
          <h1 className={styles.title}>{title}</h1>
          {badge}
        </div>
        {meta ? <span className={styles.meta}>{meta}</span> : null}
      </div>
      <span className={styles.grow} />
      {children}
      {actions ? <div className={styles.actions}>{actions}</div> : null}
    </header>
  );
}
