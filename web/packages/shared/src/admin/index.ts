import createClient from "openapi-fetch";
import type { components, paths } from "./generated.d.ts";

export type AdminPaths = paths;
export type AdminSchemas = components["schemas"];

export function createAdminClient(baseUrl = "") {
  return createClient<paths>({
    baseUrl,
    credentials: "include",
  });
}
