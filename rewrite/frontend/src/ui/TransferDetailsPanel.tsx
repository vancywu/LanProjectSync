import { useId } from "react";
import type { Job, SchedulingStatus } from "@/api";
import { Badge, Button, ProgressBar, Text, makeStyles, mergeClasses, tokens } from "@/ui/fluent";
import { ChevronDown16Regular, ChevronUp16Regular } from "@fluentui/react-icons";
import { formatBytes, formatEta, formatSpeed } from "@/lib/format";
import { jobStateLabel, phaseLabel } from "@/lib/progress";
import { niceSpeedCeiling, splitTransferPath, useTransferSeries } from "@/lib/transferTelemetry";

const CHART_WIDTH = 360;
const CHART_HEIGHT = 88;
const CHART_PAD_TOP = 6;
const CHART_PAD_BOTTOM = 6;

const useStyles = makeStyles({
  toggleBtn: {
    flexShrink: 0,
  },
  panel: {
    display: "grid",
    gap: "10px",
    padding: "10px 12px",
    borderRadius: "6px",
    border: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1,
  },
  header: {
    display: "flex",
    flexWrap: "wrap",
    alignItems: "center",
    justifyContent: "space-between",
    gap: "8px",
  },
  speedGroup: {
    display: "flex",
    alignItems: "baseline",
    gap: "8px",
    minWidth: 0,
  },
  speedValue: {
    fontSize: tokens.fontSizeBase400,
    fontWeight: tokens.fontWeightSemibold,
    fontVariantNumeric: "tabular-nums",
    color: tokens.colorNeutralForeground1,
  },
  statsRow: {
    display: "flex",
    flexWrap: "wrap",
    alignItems: "center",
    gap: "10px",
    fontSize: tokens.fontSizeBase200,
    fontVariantNumeric: "tabular-nums",
    color: tokens.colorNeutralForeground3,
  },
  chartBox: {
    position: "relative",
    borderRadius: "4px",
    border: "1px solid " + tokens.colorNeutralStroke3,
    backgroundColor: tokens.colorNeutralBackground2,
    overflow: "hidden",
    padding: "4px 6px",
  },
  chartSvg: {
    display: "block",
    width: "100%",
    height: "88px",
  },
  chartLabelTop: {
    position: "absolute",
    top: "4px",
    right: "8px",
    fontSize: "11px",
    lineHeight: "14px",
    fontVariantNumeric: "tabular-nums",
    color: tokens.colorNeutralForeground3,
    pointerEvents: "none",
  },
  chartLabelMid: {
    position: "absolute",
    top: "50%",
    right: "8px",
    transform: "translateY(-50%)",
    fontSize: "11px",
    lineHeight: "14px",
    fontVariantNumeric: "tabular-nums",
    color: tokens.colorNeutralForeground4,
    pointerEvents: "none",
  },
  chartEmptyOverlay: {
    position: "absolute",
    inset: 0,
    display: "flex",
    alignItems: "center",
    justifyContent: "center",
    fontSize: tokens.fontSizeBase200,
    color: tokens.colorNeutralForeground3,
    pointerEvents: "none",
  },
  infoGrid: {
    display: "grid",
    gap: "6px",
  },
  infoRow: {
    display: "grid",
    gridTemplateColumns: "72px minmax(0, 1fr)",
    alignItems: "start",
    gap: "8px",
    fontSize: tokens.fontSizeBase200,
    lineHeight: tokens.lineHeightBase200,
  },
  infoLabel: {
    color: tokens.colorNeutralForeground3,
    whiteSpace: "nowrap",
  },
  infoValue: {
    minWidth: 0,
    color: tokens.colorNeutralForeground1,
    fontVariantNumeric: "tabular-nums",
  },
  fileBox: {
    display: "grid",
    gap: "2px",
    minWidth: 0,
  },
  fileName: {
    fontWeight: tokens.fontWeightSemibold,
    color: tokens.colorNeutralForeground1,
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
  },
  fileDir: {
    fontSize: "11px",
    color: tokens.colorNeutralForeground3,
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
  },
  fileProgress: {
    display: "grid",
    gap: "4px",
    marginTop: "2px",
  },
  metaRow: {
    display: "grid",
    gridTemplateColumns: "repeat(auto-fit, minmax(145px, 1fr))",
    gap: "6px 12px",
  },
  metaCell: {
    display: "flex",
    alignItems: "baseline",
    justifyContent: "space-between",
    gap: "6px",
    fontSize: tokens.fontSizeBase200,
    fontVariantNumeric: "tabular-nums",
  },
  pathList: {
    display: "flex",
    flexWrap: "wrap",
    gap: "6px",
  },
});

export interface TransferDetailsToggleProps {
  expanded: boolean;
  onToggle: () => void;
  controlsId?: string;
  className?: string;
}

export function TransferDetailsToggle({
  expanded,
  onToggle,
  controlsId,
  className,
}: TransferDetailsToggleProps) {
  const styles = useStyles();
  return (
    <Button
      type="button"
      size="small"
      appearance="subtle"
      className={mergeClasses(styles.toggleBtn, className)}
      icon={expanded ? <ChevronUp16Regular /> : <ChevronDown16Regular />}
      aria-expanded={expanded}
      aria-controls={controlsId}
      onClick={onToggle}
    >
      {expanded ? "精简信息" : "详细信息"}
    </Button>
  );
}

export interface TransferDetailsPanelProps {
  id?: string;
  seriesKey: string;
  speed: number;
  currentPath?: string;
  phaseText?: string;
  bytesDone?: number;
  bytesTotal?: number;
  itemsDone?: number;
  itemsTotal?: number;
  fileDone?: number;
  fileTotal?: number;
  etaSeconds?: number;
  tone?: "active" | "paused" | "warning" | "danger";
  scheduling?: SchedulingStatus;
  note?: string;
}

function toneStrokeColor(tone: NonNullable<TransferDetailsPanelProps["tone"]>): string {
  if (tone === "paused" || tone === "warning") return tokens.colorStatusWarningForeground1;
  if (tone === "danger") return tokens.colorStatusDangerForeground1;
  return tokens.colorStatusSuccessForeground1;
}

export function jobDetailsProps(job: Job, id?: string): TransferDetailsPanelProps {
  const progress = job.progress;
  const isTransfer = progress?.phase === "transfer";
  const hasCount = !isTransfer && !!progress && progress.total > 0;
  return {
    id,
    seriesKey: job.id,
    speed: progress?.speed ?? 0,
    currentPath: progress?.path ?? "",
    phaseText: phaseLabel(progress, jobStateLabel(job.state)),
    bytesDone: isTransfer ? progress.done : undefined,
    bytesTotal: isTransfer && progress.total > 0 ? progress.total : undefined,
    itemsDone: hasCount ? progress.done : undefined,
    itemsTotal: hasCount ? progress.total : undefined,
    etaSeconds: progress?.eta,
    tone: job.state === "paused" ? "paused" : job.state === "failed" ? "danger" : "active",
    scheduling: progress?.scheduling,
    note: !progress?.path ? job.message || phaseLabel(progress, jobStateLabel(job.state)) : undefined,
  };
}

export default function TransferDetailsPanel({
  id,
  seriesKey,
  speed,
  currentPath = "",
  phaseText,
  bytesDone,
  bytesTotal,
  itemsDone,
  itemsTotal,
  fileDone,
  fileTotal,
  etaSeconds,
  tone = "active",
  scheduling,
  note,
}: TransferDetailsPanelProps) {
  const styles = useStyles();
  const rawUid = useId();
  const gradId = `speed-grad-${rawUid.replace(/[^a-zA-Z0-9_-]/g, "_")}`;
  const series = useTransferSeries(seriesKey);

  const liveSpeed = Number.isFinite(speed) && speed > 0 ? speed : 0;
  const visiblePeak = series.samples.reduce((max, s) => Math.max(max, s.speed), liveSpeed);
  const displayPeak = Math.max(series.peakSpeed, liveSpeed);
  const displayAvg = series.samples.length > 0 ? series.avgSpeed : liveSpeed;
  const ceiling = niceSpeedCeiling(visiblePeak);

  const strokeColor = toneStrokeColor(tone);
  const plotHeight = CHART_HEIGHT - CHART_PAD_TOP - CHART_PAD_BOTTOM;
  const baselineY = CHART_HEIGHT - CHART_PAD_BOTTOM;

  const samples = series.samples;
  const points: Array<{ x: number; y: number }> = [];
  if (samples.length === 1) {
    const y = baselineY - Math.min(1, samples[0].speed / ceiling) * plotHeight;
    points.push({ x: 0, y }, { x: CHART_WIDTH, y });
  } else if (samples.length >= 2) {
    const denom = samples.length - 1;
    for (let i = 0; i < samples.length; i += 1) {
      const x = (i / denom) * CHART_WIDTH;
      const ratio = Math.max(0, Math.min(1, samples[i].speed / ceiling));
      const y = baselineY - ratio * plotHeight;
      points.push({ x, y });
    }
  }

  const linePath =
    points.length > 0
      ? points.map((pt, idx) => `${idx === 0 ? "M" : "L"}${pt.x.toFixed(1)},${pt.y.toFixed(1)}`).join(" ")
      : "";
  const areaPath =
    points.length > 0
      ? `${linePath} L${points[points.length - 1].x.toFixed(1)},${baselineY.toFixed(1)} L${points[0].x.toFixed(1)},${baselineY.toFixed(1)} Z`
      : "";
  const lastPoint = points[points.length - 1];

  const { fileName, directory } = splitTransferPath(currentPath);
  const overallPercent =
    bytesTotal && bytesTotal > 0 && bytesDone !== undefined
      ? Math.min(100, Math.max(0, Math.round((bytesDone / bytesTotal) * 100)))
      : undefined;
  const currentFilePercent =
    fileTotal && fileTotal > 0 && fileDone !== undefined
      ? Math.min(100, Math.max(0, Math.round((fileDone / fileTotal) * 100)))
      : undefined;

  const etaLabel =
    etaSeconds && etaSeconds > 0
      ? formatEta(Math.ceil(etaSeconds))
      : tone === "paused"
        ? "已暂停"
        : "计算中";

  const activePaths = scheduling?.paths?.filter((p) => p.status !== "down") ?? [];

  return (
    <div id={id} className={styles.panel} data-testid="transfer-details-panel">
      <div className={styles.header}>
        <div className={styles.speedGroup}>
          <Text className={styles.speedValue}>速度：{formatSpeed(liveSpeed)}</Text>
          {phaseText ? (
            <Badge
              size="small"
              appearance="tint"
              color={tone === "danger" ? "danger" : tone === "paused" || tone === "warning" ? "warning" : "success"}
            >
              {phaseText}
            </Badge>
          ) : null}
        </div>
        <div className={styles.statsRow}>
          <span>峰值 {formatSpeed(displayPeak)}</span>
          <span>平均 {formatSpeed(displayAvg)}</span>
        </div>
      </div>

      <div className={styles.chartBox}>
        <svg
          className={styles.chartSvg}
          viewBox={`0 0 ${CHART_WIDTH} ${CHART_HEIGHT}`}
          preserveAspectRatio="none"
          role="img"
          aria-label={`实时传输速率曲线，当前 ${formatSpeed(liveSpeed)}，峰值 ${formatSpeed(displayPeak)}`}
        >
          <defs>
            <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor={strokeColor} stopOpacity={0.32} />
              <stop offset="100%" stopColor={strokeColor} stopOpacity={0.04} />
            </linearGradient>
          </defs>

          {[0, 0.25, 0.5, 0.75, 1].map((frac) => {
            const x = (frac * CHART_WIDTH).toFixed(1);
            return (
              <line
                key={`v-${frac}`}
                x1={x}
                y1={CHART_PAD_TOP}
                x2={x}
                y2={baselineY}
                stroke={tokens.colorNeutralStroke3}
                strokeWidth="1"
                strokeDasharray="2 3"
                vectorEffect="non-scaling-stroke"
              />
            );
          })}

          {[CHART_PAD_TOP, CHART_PAD_TOP + plotHeight * 0.5, baselineY].map((y, idx) => (
            <line
              key={`h-${idx}`}
              x1="0"
              y1={y.toFixed(1)}
              x2={CHART_WIDTH}
              y2={y.toFixed(1)}
              stroke={tokens.colorNeutralStroke3}
              strokeWidth="1"
              strokeDasharray={idx === 2 ? undefined : "2 3"}
              vectorEffect="non-scaling-stroke"
            />
          ))}

          {areaPath ? <path d={areaPath} fill={`url(#${gradId})`} /> : null}
          {linePath ? (
            <path
              d={linePath}
              fill="none"
              stroke={strokeColor}
              strokeWidth="2"
              strokeLinejoin="round"
              strokeLinecap="round"
              vectorEffect="non-scaling-stroke"
            />
          ) : null}
          {lastPoint && tone === "active" ? (
            <circle cx={lastPoint.x} cy={lastPoint.y} r="3" fill={strokeColor} />
          ) : null}
        </svg>

        <span className={styles.chartLabelTop}>{formatSpeed(ceiling)}</span>
        <span className={styles.chartLabelMid}>{formatSpeed(ceiling / 2)}</span>
        {samples.length === 0 ? (
          <div className={styles.chartEmptyOverlay}>等待速率采样...</div>
        ) : null}
      </div>

      <div className={styles.infoGrid}>
        <div className={styles.infoRow}>
          <span className={styles.infoLabel}>当前文件</span>
          <div className={styles.fileBox} title={currentPath || undefined}>
            {fileName ? (
              <>
                <span className={styles.fileName}>{fileName}</span>
                {directory ? <span className={styles.fileDir}>{directory}</span> : null}
              </>
            ) : (
              <Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>
                {note || "等待文件传输信息..."}
              </Text>
            )}
            {currentFilePercent !== undefined && fileDone !== undefined && fileTotal !== undefined ? (
              <div className={styles.fileProgress}>
                <ProgressBar value={currentFilePercent / 100} thickness="medium" />
                <span className={styles.fileDir}>
                  本文件：{formatBytes(fileDone)} / {formatBytes(fileTotal)} ({currentFilePercent}%)
                </span>
              </div>
            ) : null}
          </div>
        </div>

        <div className={styles.metaRow}>
          {bytesTotal && bytesTotal > 0 && bytesDone !== undefined ? (
            <div className={styles.metaCell}>
              <span className={styles.infoLabel}>总传输量</span>
              <span className={styles.infoValue}>
                {formatBytes(bytesDone)} / {formatBytes(bytesTotal)}
                {overallPercent !== undefined ? ` (${overallPercent}%)` : ""}
              </span>
            </div>
          ) : bytesDone !== undefined && bytesDone > 0 ? (
            <div className={styles.metaCell}>
              <span className={styles.infoLabel}>已传输</span>
              <span className={styles.infoValue}>{formatBytes(bytesDone)}</span>
            </div>
          ) : null}

          {itemsTotal !== undefined && itemsTotal > 0 ? (
            <div className={styles.metaCell}>
              <span className={styles.infoLabel}>项目进度</span>
              <span className={styles.infoValue}>
                {itemsDone ?? 0} / {itemsTotal} 个
              </span>
            </div>
          ) : null}

          <div className={styles.metaCell}>
            <span className={styles.infoLabel}>剩余时间</span>
            <span className={styles.infoValue}>{etaLabel}</span>
          </div>
        </div>

        {activePaths.length > 0 ? (
          <div className={styles.infoRow}>
            <span className={styles.infoLabel}>传输链路</span>
            <div className={styles.pathList}>
              {activePaths.map((path, idx) => {
                const label = path.interface || path.remote || `链路 ${idx + 1}`;
                const sharePct = Math.round(Math.max(0, Math.min(1, path.share)) * 100);
                return (
                  <Badge key={`${path.local}-${path.remote}-${idx}`} size="small" appearance="outline">
                    {label} · {sharePct}% · {formatSpeed(path.rate_bps)}
                    {path.rtt_ms > 0 ? ` · ${Math.round(path.rtt_ms)}ms` : ""}
                  </Badge>
                );
              })}
            </div>
          </div>
        ) : null}
      </div>
    </div>
  );
}
