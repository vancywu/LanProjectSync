import { useEffect, useState } from "react";
import {
  Badge, Button, Field, Input, MessageBar, Switch, Text, Textarea, makeStyles, tokens,
} from "@/ui/fluent";
import type { Project } from "@/api";
import * as api from "@/api";
import { useShell } from "@/app/AppProvider";
import AppDialog from "@/ui/AppDialog";

const useStyles = makeStyles({
  chips: { display: "flex", flexWrap: "wrap", gap: "6px" },
  ruleRow: { display: "flex", gap: "8px", alignItems: "center" },
  hint: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, cursor: "pointer" },
  chipRemove: { minWidth: 0, width: "16px", height: "16px", padding: 0, color: tokens.colorNeutralForeground3 },
});

const PRESETS: { label: string; rules: string[] }[] = [
  { label: "临时文件", rules: ["*.tmp", "*.temp", "~$*"] },
  { label: "日志", rules: ["*.log"] },
  { label: "构建与依赖", rules: ["node_modules", "dist", "build", ".next", "target"] },
  { label: "系统杂项", rules: ["Thumbs.db", ".DS_Store", "._*"] },
  { label: "Python 缓存", rules: ["__pycache__", ".venv"] },
];

export function parseExcludeRules(text: string): string[] {
  return [...new Set(text.split(/\r?\n/).map((value) => value.trim()).filter(Boolean))];
}

interface Props {
  project: Project | null;
  onClose: () => void;
}

/** Project name, write permission and exclude rules in one dialog. */
export default function ProjectDialog({ project, onClose }: Props) {
  const styles = useStyles();
  const { notify } = useShell();
  const [name, setName] = useState("");
  const [write, setWrite] = useState(false);
  const [rules, setRules] = useState<string[]>([]);
  const [rulesText, setRulesText] = useState("");
  const [customRule, setCustomRule] = useState("");
  const [error, setError] = useState("");

  function applyRules(next: string[]) {
    setRules(next);
    setRulesText(next.join("\n"));
  }

  useEffect(() => {
    if (!project) return;
    setName(project.name);
    setWrite(!!project.file_write);
    applyRules(project.excludes || []);
    setCustomRule("");
    setError("");
  }, [project]);

  function togglePreset(preset: { rules: string[] }) {
    const base = parseExcludeRules(rulesText);
    const all = preset.rules.every((rule) => base.includes(rule));
    const next = all ? base.filter((rule) => !preset.rules.includes(rule)) : [...new Set([...base, ...preset.rules])];
    applyRules(next);
  }

  function addRule() {
    const rule = customRule.trim();
    if (!rule || /[\r\n]/.test(rule)) return;
    const base = parseExcludeRules(rulesText);
    applyRules(base.includes(rule) ? base : [...base, rule]);
    setCustomRule("");
  }

  async function save() {
    if (!project) return;
    const finalRules = parseExcludeRules(rulesText);
    try {
      await api.action({ action: "project-settings", id: project.id, name, file_write: write, rules: finalRules });
      notify("项目设置已保存", "success");
      onClose();
    } catch (cause) {
      setError(String(cause));
    }
  }

  return (
    <AppDialog
      open={!!project}
      onClose={onClose}
      title="项目设置"
      badge={project ? <Badge appearance="tint" color={write ? "warning" : "subtle"}>{write ? "可写" : "只读"}</Badge> : null}
      footer={<>
        <Button appearance="secondary" onClick={onClose}>取消</Button>
        <Button appearance="primary" onClick={() => void save()}>保存</Button>
      </>}
    >
      <Field label="项目名称"><Input value={name} onChange={(_, data) => setName(data.value)} /></Field>
      <Field label="对端写入权限">
        <Switch checked={write} onChange={(_, data) => setWrite(data.checked)} label={write ? "允许写入、重命名和删除" : "只读"} />
      </Field>
      <Text weight="semibold">排除规则</Text>
      <div className={styles.chips}>
        {PRESETS.map((preset) => (
          <Button
            key={preset.label}
            size="small"
            appearance={preset.rules.every((rule) => rules.includes(rule)) ? "primary" : "outline"}
            onClick={() => togglePreset(preset)}
          >
            {preset.label}
          </Button>
        ))}
      </div>
      <div className={styles.ruleRow}>
        <Input
          value={customRule}
          placeholder="例如 *.bak 或 cache"
          onChange={(_, data) => setCustomRule(data.value)}
          onKeyDown={(event) => { if (event.key === "Enter") addRule(); }}
        />
        <Button onClick={addRule}>添加</Button>
      </div>
      <div className={styles.chips}>
        {rules.map((rule) => (
          <Badge key={rule} appearance="outline" shape="rounded" size="medium">
            {rule}
            <Button
              appearance="transparent"
              size="small"
              className={styles.chipRemove}
              aria-label={"删除规则 " + rule}
              onClick={() => applyRules(parseExcludeRules(rulesText).filter((value) => value !== rule))}
            >
              ×
            </Button>
          </Badge>
        ))}
      </div>
      <details>
        <summary className={styles.hint}>直接编辑规则</summary>
        <Textarea
          rows={5}
          value={rulesText}
          onChange={(_, data) => setRulesText(data.value)}
          onBlur={() => applyRules(parseExcludeRules(rulesText))}
          style={{ marginTop: 8 }}
        />
      </details>
      {error ? <MessageBar intent="error">{error}</MessageBar> : null}
    </AppDialog>
  );
}
