import { makeStyles, mergeClasses, tokens } from "@/ui/fluent";

export type PresenceTone = "connected" | "online" | "warning" | "error" | "offline";

const useStyles = makeStyles({
  dot: {
    display: "inline-block",
    borderRadius: "50%",
    flexShrink: 0,
  },
  sm: { width: "7px", height: "7px" },
  md: { width: "9px", height: "9px" },
  connected: {
    backgroundColor: tokens.colorPaletteGreenForeground1,
    boxShadow: "0 0 0 3px " + tokens.colorPaletteGreenBackground1,
    animationName: "gs-pulse",
    animationDuration: "2.4s",
    animationIterationCount: "infinite",
  },
  online: {
    backgroundColor: tokens.colorPaletteGreenForeground1,
  },
  warning: {
    backgroundColor: tokens.colorPaletteYellowForeground1,
  },
  error: {
    backgroundColor: tokens.colorPaletteRedForeground1,
  },
  offline: {
    backgroundColor: tokens.colorNeutralForeground4,
  },
});

interface Props {
  tone: PresenceTone;
  size?: "sm" | "md";
  title?: string;
  className?: string;
}

export default function PresenceDot({ tone, size = "sm", title, className }: Props) {
  const styles = useStyles();
  return (
    <span
      className={mergeClasses(styles.dot, styles[size], styles[tone], className)}
      title={title}
      aria-hidden={title ? undefined : "true"}
    />
  );
}
