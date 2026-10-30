import type { ReactNode } from "react";
import { makeStyles, mergeClasses, tokens } from "@fluentui/react-components";

const useStyles = makeStyles({
  list: { display: "grid", minWidth: 0 },
  row: {
    display: "flex", alignItems: "center", gap: "10px", minWidth: 0, minHeight: "44px",
    padding: "6px 4px", borderBottom: "1px solid " + tokens.colorNeutralStroke3,
    ":last-child": { borderBottom: "none" },
  },
  interactive: {
    cursor: "pointer", borderRadius: tokens.borderRadiusMedium,
    ":hover": { backgroundColor: tokens.colorNeutralBackground1Hover },
    ":focus-visible": { outline: "1px solid " + tokens.colorStrokeFocus2, outlineOffset: "-1px" },
  },
  leading: {
    display: "grid", placeItems: "center", width: "26px", height: "26px", flexShrink: 0,
    borderRadius: tokens.borderRadiusSmall, backgroundColor: tokens.colorNeutralBackground3,
    color: tokens.colorNeutralForeground2,
  },
  copy: { display: "grid", gap: "1px", minWidth: 0, flex: 1 },
  title: {
    fontSize: tokens.fontSizeBase300, lineHeight: tokens.lineHeightBase300, whiteSpace: "nowrap",
    overflow: "hidden", textOverflow: "ellipsis",
  },
  subtitle: {
    color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200,
    whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis",
  },
  mono: { fontFamily: tokens.fontFamilyMonospace },
  meta: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, whiteSpace: "nowrap", flexShrink: 0 },
  actions: { display: "flex", alignItems: "center", gap: "6px", flexShrink: 0 },
});

interface RowProps {
  title: ReactNode;
  subtitle?: ReactNode;
  leading?: ReactNode;
  badge?: ReactNode;
  meta?: ReactNode;
  actions?: ReactNode;
  onClick?: () => void;
  mono?: boolean;
  className?: string;
}

export function List({ children, className }: { children: ReactNode; className?: string }) {
  const styles = useStyles();
  return <div className={mergeClasses(styles.list, className)}>{children}</div>;
}

export function ListRow({ title, subtitle, leading, badge, meta, actions, onClick, mono, className }: RowProps) {
  const styles = useStyles();
  return (
    <div
      className={mergeClasses(styles.row, onClick && styles.interactive, className)}
      onClick={onClick}
      role={onClick ? "button" : undefined}
      tabIndex={onClick ? 0 : undefined}
      onKeyDown={onClick ? (event) => { if (event.key === "Enter" || event.key === " ") { event.preventDefault(); onClick(); } } : undefined}
    >
      {leading ? <span className={styles.leading}>{leading}</span> : null}
      <div className={styles.copy}>
        <span className={styles.title}>{title}</span>
        {subtitle ? <span className={mergeClasses(styles.subtitle, mono && styles.mono)}>{subtitle}</span> : null}
      </div>
      {badge}
      {meta ? <span className={styles.meta}>{meta}</span> : null}
      {actions ? <div className={styles.actions}>{actions}</div> : null}
    </div>
  );
}
