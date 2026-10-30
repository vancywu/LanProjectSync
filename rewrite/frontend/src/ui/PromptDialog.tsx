import { useEffect, useState } from "react";
import { Button, Field, Input, MessageBar } from "@fluentui/react-components";
import AppDialog from "./AppDialog";

interface Props {
  open: boolean;
  title: string;
  label?: string;
  initialValue?: string;
  placeholder?: string;
  submitLabel?: string;
  description?: string;
  error?: string;
  onClose: () => void;
  onSubmit: (value: string) => void;
}

/**
 * Small single-input dialog (rename, new folder, …). Keeping the reset-on-open
 * behaviour here avoids every caller re-implementing draft state.
 */
export default function PromptDialog({ open, title, label, initialValue = "", placeholder, submitLabel = "确定", description, error, onClose, onSubmit }: Props) {
  const [value, setValue] = useState(initialValue);

  useEffect(() => {
    if (open) setValue(initialValue);
  }, [open, initialValue]);

  const submit = () => {
    const next = value.trim();
    if (next) onSubmit(next);
  };

  return (
    <AppDialog
      open={open}
      onClose={onClose}
      title={title}
      size="small"
      footer={<>
        <Button appearance="secondary" onClick={onClose}>取消</Button>
        <Button appearance="primary" disabled={!value.trim()} onClick={submit}>{submitLabel}</Button>
      </>}
    >
      {label ? (
        <Field label={label} hint={description}>
          <Input
            autoFocus
            value={value}
            placeholder={placeholder}
            onChange={(_, data) => setValue(data.value)}
            onKeyDown={(event) => { if (event.key === "Enter") submit(); }}
          />
        </Field>
      ) : (
        <Input
          autoFocus
          value={value}
          placeholder={placeholder}
          onChange={(_, data) => setValue(data.value)}
          onKeyDown={(event) => { if (event.key === "Enter") submit(); }}
        />
      )}
      {error ? <MessageBar intent="error">{error}</MessageBar> : null}
    </AppDialog>
  );
}
