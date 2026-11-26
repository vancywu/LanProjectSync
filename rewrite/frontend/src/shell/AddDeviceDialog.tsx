import { useState } from "react";
import { Button, Field, Input, Text, makeStyles, tokens } from "@/ui/fluent";
import { runCommand, useAppState } from "@/app/state";
import { useShell } from "@/app/AppProvider";
import { DEFAULT_PORT, DEVICE_PLACEHOLDER_ADDRESS } from "@/lib/constants";
import AppDialog from "@/ui/AppDialog";

const useStyles = makeStyles({
  recent: {
    display: "flex",
    flexWrap: "wrap",
    alignItems: "center",
    gap: "6px",
    color: tokens.colorNeutralForeground2,
  },
});

interface Props {
  open: boolean;
  onClose: () => void;
  onConnected?: (address: string) => void;
}

export default function AddDeviceDialog({ open, onClose, onConnected }: Props) {
  const styles = useStyles();
  const state = useAppState();
  const { notify } = useShell();
  const [address, setAddress] = useState("");
  const [name, setName] = useState("");

  function submit() {
    const clean = address.trim();
    if (!clean) return;
    onClose();
    if (name.trim()) notify(`连接 ${name.trim()} …`);
    void runCommand({ action: "connect", address: clean });
    onConnected?.(clean);
    setAddress("");
    setName("");
  }

  return (
    <AppDialog
      open={open}
      onClose={onClose}
      title="添加协作设备"
      size="small"
      footer={<>
        <Button appearance="secondary" onClick={onClose}>取消</Button>
        <Button appearance="primary" disabled={!address.trim()} onClick={submit}>连接</Button>
      </>}
    >
      <Field label="对端地址" hint={`格式：IP 或 域名:${DEFAULT_PORT}`}>
        <Input
          autoFocus
          value={address}
          placeholder={`${DEVICE_PLACEHOLDER_ADDRESS}:${DEFAULT_PORT}`}
          onChange={(_, data) => setAddress(data.value)}
          onKeyDown={(event) => { if (event.key === "Enter") submit(); }}
        />
      </Field>
      <Field label="备注名称（可选）">
        <Input value={name} onChange={(_, data) => setName(data.value)} />
      </Field>
      {state.devices.length ? (
        <div className={styles.recent}>
          <Text size={200}>最近设备</Text>
          {state.devices.slice(0, 4).map((device) => (
            <Button
              key={device.id || device.address}
              size="small"
              appearance="outline"
              onClick={() => {
                setAddress(device.address);
                setName(device.name || "");
              }}
            >
              {device.name || device.address}
            </Button>
          ))}
        </div>
      ) : null}
    </AppDialog>
  );
}
