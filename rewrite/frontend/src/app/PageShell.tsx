import type { ReactNode } from "react";
import { makeStyles, mergeClasses, tokens } from "@fluentui/react-components";

// One page frame for every non-immersive workspace (hosts, sync, receive,
// history, network, settings). Keeping the max width, padding and title scale
// in one place is what makes the left edge line up when switching pages.
const useStyles = makeStyles({
  root: { height: "100%", overflow: "auto", backgroundColor: tokens.colorNeutralBackground1 },
  inner: {
    width: "100%", maxWidth: "1160px", margin: "0 auto", minHeight: "100%",
    padding: "24px 30px 36px", display: "flex", flexDirection: "column", gap: "18px",
    "@media (max-width: 900px)": { padding: "18px 20px 28px" },
  },
  header: { display: "flex", alignItems: "center", gap: "12px", flexWrap: "wrap", minHeight: "38px" },
  titles: { flex: 1, minWidth: "220px", display: "grid", gap: "2px" },
  titleRow: { display: "flex", alignItems: "center", gap: "10px", flexWrap: "wrap" },
  title: {
    margin: 0, fontSize: "24px", lineHeight: "30px",
    fontWeight: tokens.fontWeightSemibold, letterSpacing: "-0.01em",
  },
  subtitle: {
    margin: 0, color: tokens.colorNeutralForeground3,
    fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200,
  },
  actions: { display: "flex", alignItems: "center", gap: "6px", flexWrap: "wrap" },
  body: { display: "grid", gap: "16px", alignItems: "start", minWidth: 0 },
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
