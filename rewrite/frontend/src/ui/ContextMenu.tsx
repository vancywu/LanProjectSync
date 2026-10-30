import type { ReactNode } from "react";
import { Menu, MenuPopover, MenuTrigger } from "@fluentui/react-components";

interface Props {
  at: { x: number; y: number } | null;
  onClose: () => void;
  children: ReactNode;
}

/**
 * Context menu anchored to a pointer position. Files and terminal both need the
 * same hidden 1px trigger trick, so it lives in one place.
 */
export default function ContextMenu({ at, onClose, children }: Props) {
  return (
    <Menu open={!!at} onOpenChange={(_, data) => { if (!data.open) onClose(); }}>
      <MenuTrigger disableButtonEnhancement>
        <span aria-hidden="true" style={{ position: "fixed", left: at?.x || 0, top: at?.y || 0, width: 1, height: 1 }} />
      </MenuTrigger>
      <MenuPopover>{children}</MenuPopover>
    </Menu>
  );
}
