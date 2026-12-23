// BGP With The Core: every core node's session with every EasyDNS node
// (GET /easydns/bgp), loopback to loopback, read from each core node's own
// FRR; and EasyDNS's active node's routes back to the UE pools the core
// announces. The phones ask ns1 and ns2 by their own addresses: without
// these routes EasyDNS's answers would be lost.
import { useQuery } from "@tanstack/react-query";
import { api, unwrap } from "@/lib/api";
import { fmtUptime, stateTone } from "@/lib/routing";
import { bgpRouteText, nodeLabel } from "@/lib/dnspage";
import { Badge, Card, CardHeader, Dot, Empty, ErrorBox, Table, Td, Th, Tip } from "@/components/ui";

export function BGPCard() {
  const q = useQuery({ queryKey: ["easydns-bgp"], queryFn: () => unwrap(api.GET("/easydns/bgp")), refetchInterval: 10_000, retry: false });
  const b = q.data;
  const pools = b?.easydns.routes ?? [];
  return (
    <Card>
      <CardHeader
        title="BGP With The Core"
        description="Every core node peers with every EasyDNS node, loopback to loopback (multihop 2, BFD): the core announces the UE pools whose phones ask ns1 and ns2, EasyDNS accepts those alone and announces nothing. The adoption's BGP step sets it up; re-run the adoption to repeat it."
      />
      <ErrorBox error={q.error} className="mx-4 mt-3" />
      {b && b.sessions.length === 0 ? (
        <Empty title="No Sessions">
          {b.easydns.core.why || "The core plan has no EasyDNS neighbor yet: re-run the adoption on the EasyDNS Servers tab."}
        </Empty>
      ) : (
        <Table>
          <thead>
            <tr>
              <Th>Core Node</Th>
              <Th>EasyDNS Node</Th>
              <Th>Neighbor</Th>
              <Th>State</Th>
              <Th>Up For</Th>
              <Th>Prefixes Sent</Th>
              <Th>Prefixes Received</Th>
              <Th>BFD</Th>
            </tr>
          </thead>
          <tbody>
            {(b?.sessions ?? []).map((s) => {
              const tone = stateTone(s.state);
              return (
                <tr key={`${s.core}-${s.address}`}>
                  <Td>{nodeLabel(s.core, "This Core")}</Td>
                  <Td>{nodeLabel(s.easydns, "EasyDNS")}</Td>
                  <Td className="font-mono text-xs">{s.address}</Td>
                  <Td>
                    <Tip content={s.error || s.state}>
                      <Badge tone={tone}>
                        <Dot tone={tone} /> {s.state}
                      </Badge>
                    </Tip>
                  </Td>
                  <Td className="tabular-nums">{fmtUptime(s.up_ms)}</Td>
                  <Td className="tabular-nums">{s.sent}</Td>
                  <Td className="tabular-nums">{s.received}</Td>
                  <Td>{s.bfd ? <Badge tone={s.bfd === "up" ? "ok" : "err"}>{s.bfd === "up" ? "Up" : s.bfd}</Badge> : "Off"}</Td>
                </tr>
              );
            })}
          </tbody>
        </Table>
      )}
      {pools.length > 0 && (
        <div className="border-t border-line px-4 py-3">
          <div className="label-caps pb-1.5">Routes Back To The Phones (EasyDNS {nodeLabel(b?.easydns.node ?? "", "")})</div>
          <ul className="space-y-1 text-sm">
            {pools.map((r) => (
              <li key={r.pool} className="flex items-center gap-2">
                <Dot tone={r.ok ? "ok" : "err"} />
                <span className="font-mono text-xs">{r.pool}</span>
                <span className="text-fg-muted">{bgpRouteText(r)}</span>
              </li>
            ))}
          </ul>
        </div>
      )}
      {b?.easydns.error && <p className="px-4 pb-3 text-[12px] text-err">EasyDNS: {b.easydns.error}</p>}
    </Card>
  );
}
