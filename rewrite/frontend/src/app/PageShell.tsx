import type { ReactNode } from "react";
import { makeStyles, mergeClasses, tokens } from "@/ui/fluent";

// Unified content canvas frame across all scrollable workspace views.
const useStyles = makeStyles({
  root: {
    width: "100%", height: "100%", minWidth: 0, overflowY: "auto", overflowX: "hidden",
    scrollbarGutter: "stable", backgroundColor: tokens.colorNeutralBackground2,
  },
  inner: {
    width: "100%", maxWidth: "1440px", margin: "0 auto", minHeight: "100%", minWidth: 0, boxSizing: "border-box",
    padding: "22px 26px 28px", display: "flex", flexDirection: "column", gap: "18px",
    "@media (max-width: 1100px)": { padding: "18px 20px 24px" },
    "@media (max-width: 700px)": { padding: "16px 14px 20px", gap: "14px" },
  },
  header: {
    display: "flex", alignItems: "center", gap: "14px", flexWrap: "wrap", minHeight: "48px",
    paddingBottom: "2px",
  },
  titles: { flex: 1, minWidth: "200px", display: "grid", gap: "3px" },
  titleRow: { display: "flex", alignItems: "center", gap: "10px", flexWrap: "wrap" },
  title: {
    margin: 0, fontSize: "24px", lineHeight: "32px",
    fontWeight: tokens.fontWeightSemibold, letterSpacing: "-0.02em",
    color: tokens.colorNeutralForeground1,
  },
  subtitle: {
    margin: 0, color: tokens.colorNeutralForeground3,
    fontSize: tokens.fontSizeBase300, lineHeight: tokens.lineHeightBase300,
  },
  actions: { display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap" },
  body: { display: "grid", gridTemplateColumns: "minmax(0, 1fr)", width: "100%", gap: "16px", alignItems: "start", minWidth: 0 },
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
