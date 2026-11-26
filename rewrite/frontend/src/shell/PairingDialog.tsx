import { useState } from "react";
import { Button, Field, Input, MessageBar, Text, tokens } from "@/ui/fluent";
import { Eye24Regular, EyeOff24Regular } from "@fluentui/react-icons";
import { useAppState, runCommand } from "@/app/state";
import AppDialog from "@/ui/AppDialog";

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
    <AppDialog
      open={!!pairing}
      onClose={close}
      title={"配对设备" + (pairing ? " · " + pairing.name : "")}
      size="small"
      footer={<>
        <Button appearance="secondary" disabled={state.busy} onClick={close}>取消</Button>
        <Button appearance="primary" disabled={state.busy || code.trim().length < 16} onClick={submit}>{state.busy ? "正在连接" : "配对并连接"}</Button>
      </>}
    >
      {pairing?.address ? (
        <Text size={200} style={{ color: tokens.colorNeutralForeground3, fontFamily: tokens.fontFamilyBase, fontVariantNumeric: "tabular-nums" }}>
          目标地址：{pairing.address}
        </Text>
      ) : null}
      <Field label="配对码" hint="至少 16 位，区分大小写，见对方设置或设备总览">
        <Input
          autoFocus
          value={code}
          type={reveal ? "text" : "password"}
          autoComplete="off"
          spellCheck={false}
          disabled={state.busy}
          onChange={(_, data) => setCode(data.value)}
          onKeyDown={(event) => { if (event.key === "Enter") submit(); }}
          contentAfter={
            <Button
              appearance="transparent"
              size="small"
              icon={reveal ? <EyeOff24Regular /> : <Eye24Regular />}
              aria-label={reveal ? "隐藏" : "显示"}
              onClick={() => setReveal((value) => !value)}
            />
          }
        />
      </Field>
      {state.error && state.error !== "配对码不一致，请输入对方设备的配对码" ? <MessageBar intent="error">{state.error}</MessageBar> : null}
    </AppDialog>
  );
}
