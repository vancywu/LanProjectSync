import type { ReactNode } from "react";
import { makeStyles, mergeClasses, tokens } from "@/ui/fluent";

// Unified content canvas frame across all scrollable workspace views.
const useStyles = makeStyles({
  root: {
    width: "100%",
    height: "100%",
    minWidth: 0,
    overflowY: "auto",
    overflowX: "hidden",
    scrollbarGutter: "stable",
    backgroundColor: "transparent",
  },
  inner: {
    width: "100%",
    maxWidth: "1380px",
    margin: "0 auto",
    minHeight: "100%",
    minWidth: 0,
    boxSizing: "border-box",
    padding: "18px 24px 26px",
    display: "flex",
    flexDirection: "column",
    gap: "14px",
    "@media (max-width: 1100px)": { padding: "16px 18px 22px" },
    "@media (max-width: 700px)": { padding: "14px 12px 18px", gap: "12px" },
  },
  header: {
    display: "flex",
    alignItems: "center",
    gap: "12px",
    flexWrap: "wrap",
    minHeight: "42px",
  },
  titles: { flex: 1, minWidth: "200px", display: "grid", gap: "2px" },
  titleRow: { display: "flex", alignItems: "center", gap: "10px", flexWrap: "wrap" },
  title: {
    margin: 0,
    fontSize: "24px",
    lineHeight: "32px",
    fontWeight: tokens.fontWeightSemibold,
    letterSpacing: "-0.018em",
    color: tokens.colorNeutralForeground1,
  },
  subtitle: {
    margin: 0,
    color: tokens.colorNeutralForeground3,
    fontSize: tokens.fontSizeBase200,
    lineHeight: tokens.lineHeightBase200,
  },
  actions: { display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap" },
  body: { display: "grid", gridTemplateColumns: "minmax(0, 1fr)", width: "100%", gap: "14px", alignItems: "start", minWidth: 0 },
});

interface Props {
  title: string;
  subtitle?: ReactNode;
  badge?: ReactNode;
  actions?: ReactNode;
  children: ReactNode;
  className?: string;
  bodyClassName?: string;
}

export default function PageShell({ title, subtitle, badge, actions, children, className, bodyClassName }: Props) {
  const styles = useStyles();
  return (
    <div className={styles.root}>
      <div className={mergeClasses(styles.inner, className)}>
        <header className={styles.header}>
          <div className={styles.titles}>
            <div className={styles.titleRow}>
              <h1 className={styles.title}>{title}</h1>
              {badge}
            </div>
            {subtitle ? (typeof subtitle === "string" ? <p className={styles.subtitle}>{subtitle}</p> : subtitle) : null}
          </div>
          {actions ? <div className={styles.actions}>{actions}</div> : null}
        </header>
        <div className={mergeClasses(styles.body, bodyClassName)}>{children}</div>
      </div>
    </div>
  );
}
