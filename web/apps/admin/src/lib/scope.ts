import { createContext, useContext } from "react";

// A console filter only. Settings, app administration and chain health are instance-wide.
export const ApplicationScope = createContext("");
export function useAppScope() {
  return useContext(ApplicationScope);
}

export function scopeParams(appId: string) {
  return { params: { query: { app_id: appId || undefined } } };
}
