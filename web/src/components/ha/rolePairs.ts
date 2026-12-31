import { api, unwrap } from "@/lib/api";

/**
 * The pairs the core reads from their nodes' public role (TCP 7846) and
 * switches with a signed call under their own switchover key: the ePDG and
 * the Wi-Fi gateway (EasyAGW). The nodes and key cards serve both; this is
 * what differs.
 */
export type RolePairKind = "epdg" | "agw";

export interface RolePairConfig {
  kind: RolePairKind;
  /** In titles: "ePDG", "Wi-Fi Gateway". */
  title: string;
  /** In sentences: "an ePDG node", "a Wi-Fi gateway node". */
  aNode: string;
  /** In sentences: "the ePDG pair". */
  thePair: string;
  /** Live topic and query key of its settings (GET /ha/cluster/<kind>). */
  topic: string;
  queryKey: string;
  /** Help key prefixes: <nodes>.address, <key>.state ... */
  nodesHelp: string;
  keyHelp: string;
  placeholder: string;
  get: () => Promise<{ nodes: string[]; switchover_key: { set: boolean; key_id?: string } }>;
  putNodes: (nodes: string[]) => Promise<{ nodes: string[] }>;
  putKey: (key: string) => Promise<{ switchover_key: { set: boolean; key_id?: string } }>;
  deleteKey: () => Promise<unknown>;
}

export const ROLE_PAIRS: Record<RolePairKind, RolePairConfig> = {
  epdg: {
    kind: "epdg",
    title: "ePDG",
    aNode: "an ePDG node",
    thePair: "the ePDG pair",
    topic: "status:epdg",
    queryKey: "ha-epdg",
    nodesHelp: "epdg_nodes",
    keyHelp: "epdg_key",
    placeholder: "198.51.100.60",
    get: () => unwrap(api.GET("/ha/cluster/epdg")),
    putNodes: (nodes) => unwrap(api.PUT("/ha/cluster/epdg", { body: { nodes } })),
    putKey: (key) => unwrap(api.PUT("/ha/cluster/epdg/switchover-key", { body: { key } })),
    deleteKey: () => unwrap(api.DELETE("/ha/cluster/epdg/switchover-key")),
  },
  agw: {
    kind: "agw",
    title: "Wi-Fi Gateway",
    aNode: "an EasyAGW node",
    thePair: "the Wi-Fi gateway pair",
    topic: "status:agw",
    queryKey: "ha-agw",
    nodesHelp: "agw_nodes",
    keyHelp: "agw_key",
    placeholder: "198.51.100.70",
    get: () => unwrap(api.GET("/ha/cluster/agw")),
    putNodes: (nodes) => unwrap(api.PUT("/ha/cluster/agw", { body: { nodes } })),
    putKey: (key) => unwrap(api.PUT("/ha/cluster/agw/switchover-key", { body: { key } })),
    deleteKey: () => unwrap(api.DELETE("/ha/cluster/agw/switchover-key")),
  },
};
