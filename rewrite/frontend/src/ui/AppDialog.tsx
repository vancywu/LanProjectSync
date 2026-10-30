import type { ReactNode } from "react";
import {
  Button, Dialog, DialogBody, DialogContent, DialogSurface, DialogTitle,
  makeStyles, mergeClasses,
} from "@fluentui/react-components";
import { Dismiss24Regular } from "@fluentui/react-icons";

const useStyles = makeStyles({
  surface: { minWidth: 0 },
  small: { maxWidth: "440px" },
  medium: { maxWidth: "560px" },
  large: { maxWidth: "720px" },
  xlarge: { maxWidth: "960px", width: "92vw" },
  body: { minHeight: 0, gap: "10px", padding: "18px 20px" },
  title: { display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap", margin: 0 },
  content: { minHeight: 0, display: "grid", gap: "12px" },
  footer: { display: "flex", alignItems: "center", justifyContent: "flex-end", gap: "8px", flexWrap: "wrap", paddingTop: "4px", width: "100%", justifySelf: "stretch", gridColumn: "1 / -1" },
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
  /** Hide the title-bar close button when the footer already offers cancel. */
  closable?: boolean;
  contentClassName?: string;
  /** Dialogs that hold wide tables can opt out of the default max width. */
  surfaceClassName?: string;
}

/**
 * One dialog frame for the whole app: title row, close affordance, body and an
 * optional right-aligned action footer. Repeating Fluent's five-part dialog
 * boilerplate per screen is what made paddings and close buttons inconsistent.
 */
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
