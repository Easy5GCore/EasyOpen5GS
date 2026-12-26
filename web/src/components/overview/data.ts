// The Overview's data: GET /core/overview (the live status, the figures
// of the last 24 hours and the trends) and the subscriber count.
import { useQuery } from "@tanstack/react-query";
import { api, unwrap, type Schemas } from "@/lib/api";
import { useLiveQuery } from "@/lib/live";

export type Overview = Schemas["CoreOverview"];
export type Trend = Schemas["OverviewTrend"];

/** unknownWindow fills an object's figures with -1 (unknown). */
function unknownWindow<T>(keys: (keyof T)[], extra?: Partial<T>): T {
  return { ...Object.fromEntries(keys.map((k) => [k, -1])), ...extra } as T;
}

/** normalizeStatus fills in what an older API's status lacks (BGP, the
 * newer RAN gauges), so the pages can read them as unknown. */
export function normalizeStatus(st: Schemas["CoreStatus"]): Schemas["CoreStatus"] {
  const ran = unknownWindow<Schemas["CoreRAN"]>([
    "enbs", "gnbs", "ues_4g", "ues_5g", "registered_5g", "sessions", "sessions_4g", "sessions_5g",
    "upf_sessions", "data_ues", "bearers", "policy_sessions",
  ]);
  return {
    ...st,
    ran: { ...ran, ...st.ran },
    bgp: st.bgp ?? { enabled: false, asn: 0, neighbors: [] },
  };
}

/** fromStatus is the Overview of an API that has GET /core/status but not
 * yet /core/overview (an older install): the live figures, no history. */
export function fromStatus(status: Schemas["CoreStatus"]): Overview {
  return {
    status: normalizeStatus(status),
    checked_at: new Date().toISOString(),
    window_seconds: 24 * 3600,
    covered_seconds: 0,
    step_seconds: 60,
    epc: unknownWindow<Overview["epc"]>(
      ["attach_requests", "attach_complete", "attach_rejects", "auth_failures", "tau_requests", "session_requests"],
      { logs_available: false },
    ),
    sa: unknownWindow<Overview["sa"]>([
      "reg_requests", "reg_success", "reg_failures", "mob_requests", "auth_requests", "auth_failures",
      "auth_rejects", "paging_requests", "paging_success", "pdu_requests", "pdu_success", "pdu_failures",
    ]),
    user_plane: unknownWindow<Overview["user_plane"]>([
      "ul_bytes_per_sec", "dl_bytes_per_sec", "ul_pkts_per_sec", "dl_pkts_per_sec", "ul_bytes", "dl_bytes",
      "ul_packets", "dl_packets", "n4_failures", "gtp_parse_errors",
    ]),
    trends: [],
  };
}

export function useCoreOverview(enabled = true) {
  return useLiveQuery({
    topic: "status:overview", queryKey: ["core-overview"],
    queryFn: async () => {
      const r = await api.GET("/core/overview");
      if (r.response.status === 404) return fromStatus(await unwrap(api.GET("/core/status")));
      return unwrap(Promise.resolve(r));
    },
    enabled,
  });
}

/** useSubscriberTotal is the number of provisioned subscribers. */
export function useSubscriberTotal(enabled = true) {
  return useQuery({
    queryKey: ["subscribers", "total"],
    queryFn: () => unwrap(api.GET("/subscribers", { params: { query: { limit: 1 } } })),
    enabled,
    refetchInterval: 5_000,
  });
}

export const trendOf = (o: Overview, series: string) => o.trends?.find((t) => t.series === series);

/** span is the Unix-seconds range the trends cover. */
export function span(o: Overview): { from: number; to: number } {
  const to = Math.floor(new Date(o.checked_at).getTime() / 1000);
  return { from: to - o.window_seconds, to };
}
