import { Button, Text, makeStyles, tokens } from "@fluentui/react-components";
import { ChevronLeft24Regular, ChevronRight24Regular } from "@fluentui/react-icons";

const useStyles = makeStyles({
  root: { display: "flex", alignItems: "center", justifyContent: "flex-end", gap: "8px", color: tokens.colorNeutralForeground3 },
  label: { fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200, fontVariantNumeric: "tabular-nums" },
});

interface Props {
  page: number;
  pages: number;
  total: number;
  pageSize: number;
  onChange: (page: number) => void;
}

/** Compact range label + prev/next pair; page counts above ~10 stay readable. */
export default function Pager({ page, pages, total, pageSize, onChange }: Props) {
  const styles = useStyles();
  return (
    <div className={styles.root}>
      <Text className={styles.label}>
        {total ? page * pageSize + 1 : 0}–{Math.min((page + 1) * pageSize, total)} / {total}
        <span aria-hidden="true"> · </span>
        {page + 1}/{pages}
      </Text>
      <Button size="small" appearance="subtle" icon={<ChevronLeft24Regular />} disabled={page === 0} onClick={() => onChange(page - 1)} aria-label="上一页" />
      <Button size="small" appearance="subtle" icon={<ChevronRight24Regular />} disabled={page + 1 >= pages} onClick={() => onChange(page + 1)} aria-label="下一页" />
    </div>
  );
}
