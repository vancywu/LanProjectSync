import { inject } from "vue";
import type { AppContext } from "./useApp";

export function usePage(): AppContext {
  return inject<AppContext>("app")!;
}
