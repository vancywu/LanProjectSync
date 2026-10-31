import type { ReactNode } from "react";
import { makeStyles, mergeClasses } from "@/ui/fluent";

const useStyles = makeStyles({
  columns: {
    display: "grid",
    gridTemplateColumns: "repeat(2, minmax(0, 1fr))",
    gap: "16px",
    alignItems: "start",
    minWidth: 0,
    "& > *": { minWidth: 0 },
  },
  balanced: { "@media (max-width: 1100px)": { gridTemplateColumns: "minmax(0, 1fr)" } },
  remote: {
    gridTemplateColumns: "minmax(300px, 0.82fr) minmax(0, 1.6fr)",
    "@media (max-width: 1100px)": { gridTemplateColumns: "minmax(0, 1fr)" },
  },
  stack: { display: "grid", gridTemplateColumns: "minmax(0, 1fr)", gap: "16px", minWidth: 0, alignContent: "start" },
});

interface ColumnsProps {
  children: ReactNode;
  className?: string;
  variant?: "balanced" | "remote";
}

export function PageColumns({ children, className, variant = "balanced" }: ColumnsProps) {
  const styles = useStyles();
  return <div className={mergeClasses(styles.columns, styles[variant], className)}>{children}</div>;
}

interface StackProps {
  children: ReactNode;
  className?: string;
}

export function PageStack({ children, className }: StackProps) {
  const styles = useStyles();
  return <div className={mergeClasses(styles.stack, className)}>{children}</div>;
}
