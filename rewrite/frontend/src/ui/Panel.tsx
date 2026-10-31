import type { ReactNode } from "react";
import { makeStyles, mergeClasses, tokens } from "@/ui/fluent";

// The single card/section frame used by every page. Keeping the border, radius,
// header height and body rhythm here is what makes settings, sync, history and
// receive look like one product instead of four.
const useStyles = makeStyles({
  root: {
    display: "flex", flexDirection: "column", width: "100%", minWidth: 0, boxSizing: "border-box",
    border: "1px solid " + tokens.colorNeutralStroke2,
    borderRadius: "14px",
    backgroundColor: tokens.colorNeutralBackground1,
  },
  head: { display: "flex", alignItems: "center", gap: "12px", padding: "12px 16px", minHeight: "54px", minWidth: 0, flexWrap: "wrap" },
  icon: {
    display: "grid", placeItems: "center", width: "36px", height: "36px", flexShrink: 0,
    borderRadius: "11px", backgroundColor: tokens.colorBrandBackground2,
    color: tokens.colorBrandForeground2,
  },
  titles: { display: "grid", gap: "2px", minWidth: 0, flex: 1 },
  title: {
    fontSize: tokens.fontSizeBase300, lineHeight: tokens.lineHeightBase300, fontWeight: tokens.fontWeightSemibold,
    whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis",
  },
  description: {
    color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200,
    whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis",
  },
  actions: { display: "flex", alignItems: "center", gap: "6px", flexWrap: "wrap", justifyContent: "flex-end" },
  body: { display: "grid", gridTemplateColumns: "minmax(0, 1fr)", gap: "14px", padding: "0 16px 16px", minWidth: 0, boxSizing: "border-box" },
  bodyAlone: { paddingTop: "14px" },
  bodyTight: { gap: "8px" },
  footer: {
    display: "flex", alignItems: "center", gap: "6px", flexWrap: "wrap", minHeight: "42px",
    padding: "10px 16px", borderTop: "1px solid " + tokens.colorNeutralStroke3,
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
