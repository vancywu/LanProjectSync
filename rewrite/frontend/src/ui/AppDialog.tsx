import type { ReactNode } from "react";
import {
  Button, Dialog, DialogBody, DialogContent, DialogSurface, DialogTitle,
  makeStyles, mergeClasses, tokens,
} from "@/ui/fluent";
import { Dismiss24Regular } from "@fluentui/react-icons";

const useStyles = makeStyles({
  surface: { minWidth: 0, maxHeight: "calc(100vh - 40px)", padding: 0, borderRadius: "16px", overflow: "hidden" },
  small: { maxWidth: "440px", width: "calc(100vw - 32px)" },
  medium: { maxWidth: "600px", width: "calc(100vw - 32px)" },
  large: { maxWidth: "800px", width: "calc(100vw - 32px)" },
  xlarge: { maxWidth: "1040px", width: "94vw" },
  body: { minHeight: 0, maxHeight: "calc(100vh - 40px)", gap: "10px", margin: 0, padding: "12px 16px", overflow: "hidden" },
  title: { display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap", minHeight: "36px", margin: 0, fontSize: tokens.fontSizeBase400, lineHeight: tokens.lineHeightBase400, fontWeight: tokens.fontWeightSemibold },
  content: { minHeight: 0, display: "grid", alignContent: "start", gap: "10px", overflowY: "auto", overflowX: "hidden", scrollbarGutter: "stable", paddingInlineEnd: "4px" },
  footer: { display: "flex", alignItems: "center", justifyContent: "flex-end", gap: "8px", flexWrap: "wrap", paddingTop: "12px", borderTop: "1px solid var(--colorNeutralStroke3)", width: "100%", justifySelf: "stretch", gridColumn: "1 / -1" },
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
