import type { ReactNode } from "react";
import { makeStyles, mergeClasses, tokens } from "@/ui/fluent";

// Elevated card container shared across settings, sync, history, and host overview.
const useStyles = makeStyles({
  root: {
    display: "flex", flexDirection: "column", width: "100%", minWidth: 0, boxSizing: "border-box",
    border: "1px solid " + tokens.colorNeutralStroke2,
    borderRadius: "14px",
    backgroundColor: tokens.colorNeutralBackground1,
    boxShadow: "var(--gs-card-shadow)",
    overflow: "hidden",
    transitionProperty: "border-color, box-shadow",
    transitionDuration: "160ms",
  },
  head: {
    display: "flex", alignItems: "center", gap: "12px", padding: "14px 18px", minHeight: "56px",
    minWidth: 0, flexWrap: "wrap",
  },
  icon: {
    display: "grid", placeItems: "center", width: "36px", height: "36px", flexShrink: 0,
    borderRadius: "10px", backgroundColor: tokens.colorBrandBackground2,
    color: tokens.colorBrandForeground1,
    "& svg": { width: "20px", height: "20px" },
  },
  titles: { display: "grid", gap: "2px", minWidth: 0, flex: 1 },
  title: {
    fontSize: "15px", lineHeight: "21px", fontWeight: tokens.fontWeightSemibold,
    color: tokens.colorNeutralForeground1,
    whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis",
  },
  description: {
    color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200,
    whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis",
  },
  actions: { display: "flex", alignItems: "center", gap: "6px", flexWrap: "wrap", justifyContent: "flex-end" },
  body: { display: "grid", gridTemplateColumns: "minmax(0, 1fr)", gap: "14px", padding: "0 18px 18px", minWidth: 0, boxSizing: "border-box" },
  bodyAlone: { paddingTop: "18px" },
  bodyTight: { gap: "8px" },
  footer: {
    display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap", minHeight: "46px",
    padding: "10px 18px", borderTop: "1px solid " + tokens.colorNeutralStroke3,
    backgroundColor: tokens.colorNeutralBackground1Hover,
  },
});

interface Props {
  title?: ReactNode;
  icon?: ReactNode;
  description?: ReactNode;
  badge?: ReactNode;
  actions?: ReactNode;
  footer?: ReactNode;
  children: ReactNode;
  className?: string;
  bodyClassName?: string;
  /** Tighter vertical rhythm for dense lists. */
  tight?: boolean;
}

export default function Panel({ title, icon, description, badge, actions, footer, children, className, bodyClassName, tight }: Props) {
  const styles = useStyles();
  const hasHead = !!(title || actions || icon || badge);
  return (
    <section className={mergeClasses(styles.root, className)}>
      {hasHead ? (
        <header className={styles.head}>
          {icon ? <span className={styles.icon}>{icon}</span> : null}
          <div className={styles.titles}>
            <div className={styles.title}>{title}</div>
            {description ? <div className={styles.description}>{description}</div> : null}
          </div>
          {badge}
          {actions ? <div className={styles.actions}>{actions}</div> : null}
        </header>
      ) : null}
      <div className={mergeClasses(styles.body, !hasHead && styles.bodyAlone, tight && styles.bodyTight, bodyClassName)}>{children}</div>
      {footer ? <footer className={styles.footer}>{footer}</footer> : null}
    </section>
  );
}
