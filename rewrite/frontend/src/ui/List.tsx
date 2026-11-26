import type { ReactNode } from "react";
import { makeStyles, mergeClasses, tokens } from "@/ui/fluent";

const useStyles = makeStyles({
  list: { display: "grid", gap: "6px", minWidth: 0 },
  row: {
    display: "flex",
    alignItems: "center",
    gap: "10px",
    minWidth: 0,
    minHeight: "46px",
    padding: "7px 12px",
    borderRadius: "9px",
    border: "1px solid " + tokens.colorNeutralStroke3,
    backgroundColor: tokens.colorNeutralBackground2,
    transitionProperty: "background-color, border-color",
    transitionDuration: "120ms",
    ":hover": { backgroundColor: tokens.colorNeutralBackground1Hover, border: "1px solid " + tokens.colorNeutralStroke2 },
  },
  interactive: {
    cursor: "pointer",
    ":focus-visible": { outline: "2px solid " + tokens.colorBrandStroke1, outlineOffset: "-1px" },
  },
  leading: {
    display: "grid",
    placeItems: "center",
    width: "30px",
    height: "30px",
    flexShrink: 0,
    borderRadius: "8px",
    backgroundColor: tokens.colorBrandBackground2,
    color: tokens.colorBrandForeground1,
    "& svg": { width: "16px", height: "16px" },
  },
  copy: { display: "grid", gap: "1px", minWidth: 0, flex: 1 },
  title: {
    fontSize: tokens.fontSizeBase300,
    lineHeight: tokens.lineHeightBase300,
    fontWeight: tokens.fontWeightSemibold,
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
  },
  subtitle: {
    color: tokens.colorNeutralForeground3,
    fontSize: tokens.fontSizeBase200,
    lineHeight: tokens.lineHeightBase200,
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
  },
  mono: { fontFamily: tokens.fontFamilyBase, fontVariantNumeric: "tabular-nums" },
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
