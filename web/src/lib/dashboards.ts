import { withBase } from "./base.ts";
/**
import { withBase } from "./base.ts";
 * The provisioned Grafana dashboards (scripts/gen-dashboards.py), by what they
 * show. Link to one with the in-app page (dashboardPage) or Grafana itself
 * (dashboardURL); the Go side has the same UIDs in
 * internal/observability/observability.go.
 */
export const dashboards = {
  overview: "eo5gs-overview",
  "5gc": "eo5gs-5gc",
  epc: "eo5gs-epc",
  nrf: "eo5gs-nrf",
  scp: "eo5gs-scp",
  ausf: "eo5gs-ausf",
  udm: "eo5gs-udm",
  udr: "eo5gs-udr",
  nssf: "eo5gs-nssf",
  bsf: "eo5gs-bsf",
  sgwc: "eo5gs-sgwc",
  sgwu: "eo5gs-sgwu",
  userPlane: "eo5gs-user-plane",
  routing: "eo5gs-routing",
  dns: "eo5gs-dns",
  mongodb: "eo5gs-mongodb",
  host: "eo5gs-host",
} as const;

export type DashboardKey = keyof typeof dashboards;

/** Grafana's own page for a dashboard, behind the app's session. */
export function dashboardURL(key: DashboardKey) {
  return withBase(`/grafana/d/${dashboards[key]}`);
}

/** The app's Dashboards page with a dashboard chosen, as a router location. */
export function dashboardPage(key: DashboardKey) {
  return { to: "/dashboards", search: { board: dashboards[key] } } as const;
}
