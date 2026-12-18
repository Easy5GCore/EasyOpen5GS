// CPU suggestions for the native SGW-U and UPF (Core setup, data plane cards).
//
// The server proposes the list (GET /core/cpu-suggestion: the host's CPU count,
// minus the CPUs kept for the control plane and the other function's pinned
// CPUs); this file decides when to ask for it and when to offer it again.

/** The answer of GET /core/cpu-suggestion. */
export interface CpuSuggestion {
  cpus: number;
  reserved: number;
  workers: number;
  cpu_affinity: number[];
}

/** avoidQuery is the `avoid` parameter for the CPUs the other function is pinned to. */
export function avoidQuery(cpus: number[] | null | undefined): string {
  return (cpus ?? []).join(",");
}

/**
 * cpuListNeedsHelp says whether the suggestion should be offered for a CPU
 * list: it is empty, names a CPU the host doesn't have (a VM resize), lists a
 * CPU twice, or shares a CPU with the other function.
 */
export function cpuListNeedsHelp(list: number[] | null | undefined, hostCpus: number, other: number[] | null | undefined): boolean {
  const l = list ?? [];
  if (l.length === 0) return true;
  const seen = new Set<number>();
  const o = new Set(other ?? []);
  for (const c of l) {
    if (hostCpus > 0 && c >= hostCpus) return true;
    if (seen.has(c) || o.has(c)) return true;
    seen.add(c);
  }
  return false;
}

/** whySuggest names the reason a suggestion is offered, for the hint under the field. */
export function whySuggest(list: number[] | null | undefined, hostCpus: number, other: number[] | null | undefined): string {
  const l = list ?? [];
  if (l.length === 0) return "No CPUs are pinned.";
  if (hostCpus > 0 && l.some((c) => c >= hostCpus)) return `This host has ${hostCpus} CPUs (0-${hostCpus - 1}); a listed CPU doesn't exist.`;
  if (new Set(l).size !== l.length) return "A CPU is listed twice.";
  if (l.some((c) => (other ?? []).includes(c))) return "A CPU is also used by the other data-plane function.";
  return "";
}

/** The note shown when the backend is socket: workers and CPU pinning don't apply. */
export function socketNote(nf: "SGW-U" | "UPF"): string {
  const one = nf === "SGW-U" ? "relays every packet in one thread" : "forwards every packet in one thread";
  return `With the socket backend the ${nf} ${one}, so workers and CPU pinning don't apply. They are left out of the file; switching back to native suggests CPUs again.`;
}
