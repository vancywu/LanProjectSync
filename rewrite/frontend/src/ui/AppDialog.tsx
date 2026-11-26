import type { ReactNode } from "react";
import {
  Button, Dialog, DialogBody, DialogContent, DialogSurface, DialogTitle,
  makeStyles, mergeClasses, tokens,
} from "@/ui/fluent";
import { Dismiss24Regular } from "@fluentui/react-icons";

const useStyles = makeStyles({
  surface: {
    minWidth: 0,
    maxHeight: "calc(100vh - 36px)",
    padding: 0,
    borderRadius: "12px",
    overflow: "hidden",
    border: "1px solid " + tokens.colorNeutralStroke2,
    boxShadow: "var(--gs-dialog-shadow)",
  },
  small: { maxWidth: "430px", width: "calc(100vw - 32px)" },
  medium: { maxWidth: "580px", width: "calc(100vw - 32px)" },
  large: { maxWidth: "800px", width: "calc(100vw - 32px)" },
  xlarge: { maxWidth: "1060px", width: "94vw" },
  body: { minHeight: 0, maxHeight: "calc(100vh - 36px)", gap: "12px", margin: 0, padding: "16px 20px", overflow: "hidden" },
  title: {
    display: "flex",
    alignItems: "center",
    gap: "8px",
    flexWrap: "wrap",
    minHeight: "32px",
    margin: 0,
    fontSize: "18px",
    lineHeight: "26px",
    fontWeight: tokens.fontWeightSemibold,
  },
  content: {
    minHeight: 0,
    display: "grid",
    alignContent: "start",
    gap: "12px",
    overflowY: "auto",
    overflowX: "hidden",
    scrollbarGutter: "stable",
    paddingInlineEnd: "4px",
  },
  footer: {
    display: "flex",
    alignItems: "center",
    justifyContent: "flex-end",
    gap: "8px",
    flexWrap: "wrap",
    paddingTop: "12px",
    borderTop: "1px solid " + tokens.colorNeutralStroke3,
    width: "100%",
    justifySelf: "stretch",
    gridColumn: "1 / -1",
  },
});

type Size = "small" | "medium" | "large" | "xlarge";

interface Props {
  open: boolean;
  onClose: () => void;
  title: ReactNode;
  badge?: ReactNode;
  size?: Size;
  children: ReactNode;
  footer?: ReactNode;
  closable?: boolean;
  contentClassName?: string;
  surfaceClassName?: string;
}

export default function AppDialog({
  open, onClose, title, badge, size = "medium", children, footer, closable = true, contentClassName, surfaceClassName,
}: Props) {
  const styles = useStyles();
  return (
    <Dialog open={open} onOpenChange={(_, data) => { if (!data.open) onClose(); }}>
      <DialogSurface className={mergeClasses(styles.surface, styles[size], surfaceClassName)}>
        <DialogBody className={styles.body}>
          <DialogTitle
            className={styles.title}
            action={closable ? <Button appearance="subtle" size="small" icon={<Dismiss24Regular />} onClick={onClose} aria-label="关闭对话框" /> : undefined}
          >
            <span>{title}</span>
            {badge}
          </DialogTitle>
          <DialogContent className={mergeClasses(styles.content, contentClassName)}>{children}</DialogContent>
          {footer ? <div className={styles.footer}>{footer}</div> : null}
        </DialogBody>
      </DialogSurface>
    </Dialog>
  );
}
