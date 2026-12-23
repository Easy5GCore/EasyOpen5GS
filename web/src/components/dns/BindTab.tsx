// The Core BIND (Local) tab: this core's own BIND (named) while it serves
// the core's DNS (dns.mode local): the service's state, the addresses it
// listens on, the zones it holds and the UE DNS, with the way to its files
// (the BIND component). Once EasyDNS is owned, a banner points at the
// handover that retires it; after the handover the tab is gone.
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { FileCode2 } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { useCan } from "@/lib/auth";
import type { EasyDNSStatus } from "@/lib/easydns";
import { bindBanner, purposeInfo, ueDNSText } from "@/lib/dnspage";
import { fmtRelative } from "@/lib/utils";
import { Badge, Button, Callout, Card, CardHeader, Dot, Table, Td, Th } from "@/components/ui";

const unit = "named.service";

export function BindTab({ status }: { status?: EasyDNSStatus }) {
  const can = useCan();
  const svc = useQuery({
    queryKey: ["services"],
    queryFn: () => unwrap(api.GET("/services")),
    refetchInterval: 5000,
    enabled: can("services.read"),
  });
  const man = useQuery({ queryKey: ["link-dns"], queryFn: () => unwrap(api.GET("/link/dns", { params: { query: {} } })) });
  const named = (svc.data ?? []).find((s) => s.name === unit);
  const active = named?.active_state === "active";
  const banner = bindBanner(!!status?.adopted, man.data?.dns?.mode);
  const m = man.data;
  return (
    <div className="space-y-4">
      {banner && (
        <Callout tone="warn" title={banner}>
          The EasyDNS servers this core owns already serve every record below. The handover moves the core's resolver and its UEs to ns1 and
          ns2, lets EasyDNS take over the core's DNS address, and stops named on both core nodes (it stays installed, to roll back).
        </Callout>
      )}
      <Card>
        <CardHeader
          title={
            <span className="flex items-center gap-2">
              Core BIND (Local)
              {named ? (
                <Badge tone={active ? "ok" : "err"}>
                  <Dot tone={active ? "ok" : "err"} /> {active ? "Running" : named.active_state === "inactive" ? "Stopped" : named.active_state}
                </Badge>
              ) : (
                <Badge>Unknown</Badge>
              )}
            </span>
          }
          description="This core's own BIND (named): it answers the core's network functions and UEs on the core's DNS address. Its files are rendered from the core plan; hand edits to them are kept."
          actions={
            <Link to="/config/$component" params={{ component: "dns" }}>
              <Button size="sm" variant="outline">
                <FileCode2 className="size-3.5" /> Edit the BIND Files
              </Button>
            </Link>
          }
        />
        <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 px-4 py-3 text-sm">
          <dt className="text-fg-muted">Service:</dt>
          <dd>
            <span className="font-mono text-xs">{unit}</span>
            {named?.active_since && active && <span className="text-fg-muted"> Since: {fmtRelative(named.active_since)}</span>}
          </dd>
          <dt className="text-fg-muted">Listens On:</dt>
          <dd className="font-mono text-xs leading-5">{(m?.dns?.listen ?? []).join(", ") || "None"}</dd>
          <dt className="text-fg-muted">Recursion:</dt>
          <dd>{m?.dns?.recursion?.enabled ? `On, for: ${(m.dns.recursion.clients ?? []).join(", ") || "None"}` : "Off"}</dd>
          <dt className="text-fg-muted">UE DNS:</dt>
          <dd className="font-mono text-xs leading-5">{ueDNSText(m?.dns?.recursion?.ue_dns)}</dd>
        </dl>
      </Card>
      <Card>
        <CardHeader title="Zones" description="The zones this core's BIND holds, in named.conf.local's order (their records: the Records tab)." />
        <Table>
          <thead>
            <tr>
              <Th>Zone</Th>
              <Th>Purpose</Th>
              <Th>Records</Th>
              <Th>Serial</Th>
            </tr>
          </thead>
          <tbody>
            {(m?.zones ?? []).map((z) => (
              <tr key={z.name}>
                <Td className="font-mono text-xs">{z.name}</Td>
                <Td>{purposeInfo(z.purpose).title}</Td>
                <Td className="tabular-nums">{z.records?.length ?? 0}</Td>
                <Td className="tabular-nums">{z.soa?.serial}</Td>
              </tr>
            ))}
          </tbody>
        </Table>
      </Card>
    </div>
  );
}
