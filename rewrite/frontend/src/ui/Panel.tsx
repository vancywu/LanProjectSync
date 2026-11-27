import type { ReactNode } from "react";
import { makeStyles, mergeClasses, tokens } from "@/ui/fluent";

// Elevated card container shared across device workspace, settings, history, and overview.
const useStyles = makeStyles({
  root: {
    display: "flex",
    flexDirection: "column",
    width: "100%",
    minWidth: 0,
    boxSizing: "border-box",
    border: "1px solid " + tokens.colorNeutralStroke2,
    borderRadius: "12px",
    backgroundColor: tokens.colorNeutralBackground1,
    boxShadow: "var(--gs-card-shadow)",
    overflow: "hidden",
    transitionProperty: "border-color, box-shadow",
    transitionDuration: "150ms",
  },
  head: {
    display: "flex",
    alignItems: "center",
    gap: "10px",
    padding: "12px 16px",
    minHeight: "48px",
    minWidth: 0,
    flexWrap: "wrap",
  },
  headCompact: {
    padding: "10px 14px",
    minHeight: "42px",
  },
  icon: {
    display: "grid",
    placeItems: "center",
    width: "32px",
    height: "32px",
    flexShrink: 0,
    borderRadius: "8px",
    backgroundColor: tokens.colorBrandBackground2,
    color: tokens.colorBrandForeground1,
    "& svg": { width: "18px", height: "18px" },
  },
  titles: { display: "grid", gap: "1px", minWidth: 0, flex: 1 },
  title: {
    fontSize: tokens.fontSizeBase400,
    lineHeight: tokens.lineHeightBase400,
    fontWeight: tokens.fontWeightSemibold,
    color: tokens.colorNeutralForeground1,
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
  },
  description: {
    color: tokens.colorNeutralForeground3,
    fontSize: tokens.fontSizeBase200,
    lineHeight: tokens.lineHeightBase200,
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
  },
  actions: { display: "flex", alignItems: "center", gap: "6px", flexWrap: "wrap", justifyContent: "flex-end" },
  body: {
    flex: "1 1 auto",
    display: "grid",
    alignContent: "start",
    gridTemplateColumns: "minmax(0, 1fr)",
    gap: "12px",
    padding: "0 16px 16px",
    minWidth: 0,
    boxSizing: "border-box",
  },
  bodyAlone: { paddingTop: "16px" },
  bodyTight: { gap: "8px", padding: "0 14px 14px" },
  footer: {
    marginTop: "auto",
    display: "flex",
    alignItems: "center",
    gap: "8px",
    flexWrap: "wrap",
    minHeight: "42px",
    padding: "9px 16px",
    borderTop: "1px solid " + tokens.colorNeutralStroke3,
    backgroundColor: tokens.colorNeutralBackground2,
  },
});

interface Props {
  title?: ReactNode;
  icon?: ReactNode;
  description?: ReactNode;
  badge?: ReactNode;
  actions?: ReactNode;
  footer?: ReactNode;
  children?: ReactNode;
  className?: string;
  bodyClassName?: string;
  tight?: boolean;
  onClick?: () => void;
}

export default function Panel({ title, icon, description, badge, actions, footer, children, className, bodyClassName, tight, onClick }: Props) {
  const styles = useStyles();
  const hasHead = !!(title || actions || icon || badge);
  const hasBody = children !== undefined && children !== null && children !== false && (!Array.isArray(children) || children.length > 0);
  return (
    <section className={mergeClasses(styles.root, className)} onClick={onClick}>
      {hasHead ? (
        <header className={mergeClasses(styles.head, tight && styles.headCompact)}>
          {icon ? <span className={styles.icon}>{icon}</span> : null}
          <div className={styles.titles}>
            <div className={styles.title}>{title}</div>
            {description ? <div className={styles.description}>{description}</div> : null}
          </div>
          {badge}
          {actions ? <div className={styles.actions}>{actions}</div> : null}
        </header>
      ) : null}
      {hasBody ? <div className={mergeClasses(styles.body, !hasHead && styles.bodyAlone, tight && styles.bodyTight, bodyClassName)}>{children}</div> : null}
      {footer ? <footer className={styles.footer}>{footer}</footer> : null}
    </section>
  );
}
