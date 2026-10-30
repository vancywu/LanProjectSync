import type { ReactNode } from "react";
import { makeStyles, mergeClasses, tokens } from "@fluentui/react-components";

// The single card/section frame used by every page. Keeping the border, radius,
// header height and body rhythm here is what makes settings, sync, history and
// receive look like one product instead of four.
const useStyles = makeStyles({
  root: {
    display: "flex", flexDirection: "column", minWidth: 0, flexShrink: 0,
    border: "1px solid " + tokens.colorNeutralStroke2,
    borderRadius: tokens.borderRadiusLarge,
    backgroundColor: tokens.colorNeutralBackground1,
  },
  head: { display: "flex", alignItems: "center", gap: "10px", padding: "8px 10px 8px 16px", minHeight: "48px", flexWrap: "wrap" },
  icon: {
    display: "grid", placeItems: "center", width: "26px", height: "26px", flexShrink: 0,
    borderRadius: tokens.borderRadiusSmall, backgroundColor: tokens.colorNeutralBackground3,
    color: tokens.colorNeutralForeground2,
  },
  titles: { display: "grid", gap: "1px", minWidth: 0, flex: 1 },
  title: {
    fontSize: tokens.fontSizeBase400, lineHeight: tokens.lineHeightBase400, fontWeight: tokens.fontWeightSemibold,
    whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis",
  },
  description: {
    color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200,
    whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis",
  },
  actions: { display: "flex", alignItems: "center", gap: "6px", flexWrap: "wrap", justifyContent: "flex-end" },
  body: { display: "grid", gap: "14px", padding: "0 16px 16px", minWidth: 0 },
  bodyAlone: { paddingTop: "16px" },
  bodyTight: { gap: "10px" },
  footer: {
    display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap", minHeight: "48px",
    padding: "8px 16px", borderTop: "1px solid " + tokens.colorNeutralStroke3,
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
