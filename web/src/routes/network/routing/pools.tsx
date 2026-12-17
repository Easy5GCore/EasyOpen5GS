// The core plan's UE pools on the network pages: read-only, edited in Data
// networks. Not the model's UE pool routes, which route the pools of packet
// cores on other hosts.
import { Link } from "@tanstack/react-router";
import type { Schemas } from "@/lib/api";
import { corePoolReturn } from "@/lib/routing";
import { Badge, Card, CardHeader, Table, Td, Th } from "@/components/ui";

type CorePool = Schemas["NetworkCorePool"];

/** CorePoolsCard lists each data network's UE pool from the core plan in
 * force, with how replies reach its phones (NAT, BGP). */
export function CorePoolsCard({ pools }: { pools: CorePool[] }) {
  return (
    <Card>
      <CardHeader
        title="This core's UE pools"
        description="Each data network's UE pool, from the core plan in force. The UPF on this host routes them on its tunnel interface, so they need no route here. Read-only: edit them in Data networks."
        actions={
          <Link to="/dnn" className="text-[12.5px] text-accent hover:underline">
            Edit in Data networks
          </Link>
        }
      />
      <Table>
        <thead>
          <tr>
            <Th>Data network</Th>
            <Th>UE pool</Th>
            <Th>Gateway</Th>
            <Th>Interface</Th>
            <Th>How replies reach the phones</Th>
          </tr>
        </thead>
        <tbody>
          {pools.map((p) => (
            <tr key={p.dnn + p.subnet}>
              <Td className="font-medium">{p.dnn}</Td>
              <Td className="mono">{p.subnet}</Td>
              <Td className="mono">{p.gateway || "—"}</Td>
              <Td className="mono">{p.interface}</Td>
              <Td className="text-[12.5px]">
                <span className="inline-flex flex-wrap items-center gap-1.5">
                  {p.nat && <Badge tone="neutral">NAT</Badge>}
                  {p.announced && <Badge tone="info">BGP</Badge>}
                  <span className="text-fg-muted">{corePoolReturn(p)}</span>
                </span>
              </Td>
            </tr>
          ))}
          {pools.length === 0 && (
            <tr>
              <Td colSpan={5} className="text-fg-muted">
                No core plan is deployed yet: the pools appear here once it is.
              </Td>
            </tr>
          )}
        </tbody>
      </Table>
    </Card>
  );
}
