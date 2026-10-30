import { useState } from "react";
import { Button, Dialog, DialogActions, DialogBody, DialogContent, DialogSurface, DialogTitle, Field, Input, MessageBar, Text } from "@fluentui/react-components";
import { useAppState, runCommand } from "@/app/state";

export default function PairingDialog() {
  const state = useAppState();
  const [code, setCode] = useState("");
  const [reveal, setReveal] = useState(false);
  const pairing = state.pairing;

  const close = () => { if (state.busy) return; setCode(""); void runCommand({ action: "cancel-pairing" }); };
  const submit = () => {
    if (!pairing) return;
    void runCommand({ action: "pair-connect", id: pairing.id, address: pairing.address, code: code.trim() });
  };

  return (
    <Dialog open={!!pairing} onOpenChange={(_, data) => { if (!data.open) close(); }}>
      <DialogSurface>
        <DialogBody>
          <DialogTitle>配对设备{pairing ? " · " + pairing.name : ""}</DialogTitle>
          <DialogContent style={{ display: "grid", gap: "12px" }}>
            <Text>输入对方设置中的配对码。配对成功后，两台设备会记住彼此的证书。</Text>
            <Field label="配对码" hint="至少 16 位，区分大小写">
              <Input value={code} type={reveal ? "text" : "password"} autoComplete="off" spellCheck={false}
                disabled={state.busy} onChange={(_, data) => setCode(data.value)} onKeyDown={(event) => { if (event.key === "Enter") submit(); }}
                contentAfter={<Button appearance="transparent" size="small" onClick={() => setReveal((v) => !v)}>{reveal ? "隐藏" : "显示"}</Button>} />
            </Field>
            {state.error && state.error !== "配对码不一致，请输入对方设备的配对码" ? <MessageBar intent="error">{state.error}</MessageBar> : null}
          </DialogContent>
          <DialogActions>
            <Button appearance="secondary" disabled={state.busy} onClick={close}>取消</Button>
            <Button appearance="primary" disabled={state.busy || code.trim().length < 16} onClick={submit}>{state.busy ? "正在连接" : "配对并连接"}</Button>
          </DialogActions>
        </DialogBody>
      </DialogSurface>
    </Dialog>
  );
}