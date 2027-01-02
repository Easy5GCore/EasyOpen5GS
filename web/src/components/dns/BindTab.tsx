// The Core BIND (Local) tab: this core's own BIND (named). In DNS mode local
// it holds the core's zones: the service's state, the addresses it listens
// on, the zones and the UE DNS, with the way to its files (the BIND
// component); once EasyDNS is owned, a banner points at the handover. After
// the handover (dns.mode easydns) it is a forward-only cache of ns1 and ns2
// for this host alone (127.0.0.1, no zones).
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { FileCode2 } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { useLiveQuery } from "@/lib/live";
import { useCan } from "@/lib/auth";
import type { EasyDNSStatus } from "@/lib/easydns";
import { bindBanner, purposeInfo, ueDNSText } from "@/lib/dnspage";
import { fmtRelative } from "@/lib/utils";
import { Badge, Button, Callout, Card, CardHeader, Dot, Empty, Table, Td, Th } from "@/components/ui";

const unit = "named.service";

export function BindTab({ status }: { status?: EasyDNSStatus }) {
  const can = useCan();
  const svc = useLiveQuery({
    topic: "status:services",
    queryKey: ["services"],
    queryFn: () => unwrap(api.GET("/services")),
    enabled: can("services.read"),
  });
  const man = useQuery({ queryKey: ["link-dns"], queryFn: () => unwrap(api.GET("/link/dns", { params: { query: {} } })) });
  const named = (svc.data ?? []).find((s) => s.name === unit);
  const active = named?.active_state === "active";
  const banner = bindBanner(!!status?.adopted, man.data?.dns?.mode);
  const m = man.data;
  const cache = m?.dns?.mode === "easydns";
  return (
    <div className="space-y-4">
      {banner && (
        <Callout tone="warn" title={banner}>
          The EasyDNS servers this core owns already serve every record below. The handover keeps the phones' DNS address (on L3 EasyDNS takes it over as a floating address; on L2 the phones get EasyDNS's floating recursive address), and turns this BIND into a forward-only cache of ns1 and ns2 for its own host (127.0.0.1, no zones).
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
          description={
            cache
              ? "This core's own BIND (named), a forward-only cache: it answers this host alone (127.0.0.1) and asks the EasyDNS servers, the only authoritative servers of the core's names. Its files are rendered from the core plan; hand edits to them are kept."
              : "This core's own BIND (named): it answers the core's network functions and UEs on the core's DNS address. Its files are rendered from the core plan; hand edits to them are kept."
          }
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
          <dd className="font-mono text-xs leading-5">{["127.0.0.1", ...(m?.dns?.listen ?? [])].join(", ")}</dd>
          {cache ? (
            <>
              <dt className="text-fg-muted">Forwards To:</dt>
              <dd className="font-mono text-xs leading-5">{(m?.dns?.servers ?? []).join(", ") || "None"}</dd>
            </>
          ) : (
            <>
              <dt className="text-fg-muted">Recursion:</dt>
              <dd>{m?.dns?.recursion?.enabled ? `On, for: ${(m.dns.recursion.clients ?? []).join(", ") || "None"}` : "Off"}</dd>
            </>
          )}
          <dt className="text-fg-muted">UE DNS:</dt>
          <dd className="font-mono text-xs leading-5">{ueDNSText(m?.dns?.recursion?.ue_dns)}</dd>
        </dl>
      </Card>
      {cache ? (
        <Card>
          <Empty title="No Zones">The EasyDNS servers hold them all (the Records tab).</Empty>
        </Card>
      ) : (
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
      )}
    </div>
  );
}
