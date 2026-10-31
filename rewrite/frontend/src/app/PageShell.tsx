import type { ReactNode } from "react";
import { makeStyles, mergeClasses, tokens } from "@/ui/fluent";

// One page frame for every non-immersive workspace (hosts, sync, receive,
// history, network, settings). Keeping the max width, padding and title scale
// in one place is what makes the left edge line up when switching pages.
const useStyles = makeStyles({
  root: { width: "100%", height: "100%", minWidth: 0, overflowY: "auto", overflowX: "hidden", scrollbarGutter: "stable", backgroundColor: tokens.colorNeutralBackground2 },
  inner: {
    width: "100%", maxWidth: "1520px", margin: "0 auto", minHeight: "100%", minWidth: 0, boxSizing: "border-box",
    padding: "22px 24px 26px", display: "flex", flexDirection: "column", gap: "16px",
    "@media (max-width: 1100px)": { padding: "20px 20px 24px" },
    "@media (max-width: 700px)": { padding: "16px 14px 20px", gap: "14px" },
  },
  header: { display: "flex", alignItems: "center", gap: "14px", flexWrap: "wrap", minHeight: "48px" },
  titles: { flex: 1, minWidth: "200px", display: "grid", gap: "2px" },
  titleRow: { display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap" },
  title: {
    margin: 0, fontSize: tokens.fontSizeBase500, lineHeight: tokens.lineHeightBase500,
    fontWeight: tokens.fontWeightSemibold, letterSpacing: "-0.01em",
  },
  subtitle: {
    margin: 0, color: tokens.colorNeutralForeground3,
    fontSize: tokens.fontSizeBase300, lineHeight: tokens.lineHeightBase300,
  },
  actions: { display: "flex", alignItems: "center", gap: "6px", flexWrap: "wrap" },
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
