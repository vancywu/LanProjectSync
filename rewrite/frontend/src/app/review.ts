/** Parameters of the most recent prepare call, reused by "use selected range". */
export type PrepareContext = { project: string; remote: string; direction: "push" | "pull"; mirror: boolean; snapshot: boolean };

export let lastPrepare: PrepareContext | null = null;

export function rememberPrepare(context: PrepareContext) {
  lastPrepare = context;
}
