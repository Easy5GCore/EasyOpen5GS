import { Fragment, useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArrowRight, Search } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { cn } from "@/lib/utils";
import {
  filterGroups,
  filterLinks,
  linkCounts,
  linkTone,
  roleBadge,
  summary,
  type IPGroup,
  type IPLink,
  type IPRow,
} from "@/lib/ipinfo";
import { Badge, Card, CardHeader, Empty, ErrorBox, Input, Spinner, Table, Td, Th } from "@/components/ui";

/** Every address in use in the cluster, by host and function, then the
 * routing links between the hosts (GET /network/addresses). */
export function IPInformation() {
  const q = useQuery({
    queryKey: ["network-addresses"],
    queryFn: () => unwrap(api.GET("/network/addresses")),
    refetchInterval: 5000,
  });
  const [query, setQuery] = useState("");
  const groups = useMemo(() => filterGroups(q.data?.groups ?? [], query), [q.data, query]);
  const links = useMemo(() => filterLinks(q.data?.links ?? [], query), [q.data, query]);

  if (q.isPending) {
    return (
      <div className="flex justify-center py-16">
        <Spinner />
      </div>
    );
  }
  if (q.error || !q.data) return <ErrorBox error={q.error} />;
  const d = q.data;
  const counts = linkCounts(d.links);

  return (
    <div className="flex flex-col gap-4">
      <Card>
        <div className="flex flex-wrap items-center gap-x-6 gap-y-3 px-4 py-3">
          <div className="relative min-w-60 flex-1">
            <Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-fg-subtle" />
            <Input
              className="pl-8"
              placeholder="Filter Addresses"
              aria-label="Filter Addresses"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
          </div>
          <p className="text-xs text-fg-muted tabular-nums">Showing: {summary(groups, links)}</p>
          <div className="flex flex-wrap items-center gap-1.5 text-xs text-fg-muted">
            <span>Legend:</span>
            <Badge tone="ok">Active</Badge>
            <Badge tone="accent">Standby</Badge>
            <Badge tone="neutral">Live: Read From The Node</Badge>
            <Badge tone="neutral">Pair Identity: Only If A Node Is Unreachable</Badge>
          </div>
        </div>
        {d.notes.length > 0 && (
          <ul className="space-y-0.5 border-t border-line px-4 py-2 text-xs text-fg-muted">
            {d.notes.map((n) => (
              <li key={n}>{n}</li>
            ))}
          </ul>
        )}
      </Card>

      {groups.length === 0 && links.length === 0 && (
        <Card>
          <Empty title="Nothing Matches">No address or link matches that filter.</Empty>
        </Card>
      )}

      {groups.map((g) => (
        <GroupCard key={`${g.kind}-${g.title}`} g={g} />
      ))}

      {links.length > 0 && (
        <Card>
          <CardHeader
            title="Routing Links Between Hosts"
            description="The pair link, the management heartbeat, each node's OSPF adjacency to the upstream router and its BGP session to EasyIMS, with live state and what each is for."
            actions={
              <div className="flex items-center gap-1.5">
                <Badge tone="ok">Good: {counts.ok}</Badge>
                {counts.warn > 0 && <Badge tone="warn">Check: {counts.warn}</Badge>}
                <Badge tone={counts.bad > 0 ? "err" : "neutral"}>Bad: {counts.bad}</Badge>
              </div>
            }
          />
          <LinksTable links={links} />
        </Card>
      )}
    </div>
  );
}

function GroupCard({ g }: { g: IPGroup }) {
  const role = g.kind === "host" || (g.kind === "ims" && g.role) ? roleBadge(g.role) : null;
  return (
    <Card className="overflow-hidden">
      <CardHeader
        title={
          <span className="flex flex-wrap items-center gap-2">
            {g.title}
            {role && <Badge tone={role.tone}>{role.label}</Badge>}
            {g.local && <Badge tone="neutral">This Node</Badge>}
            {g.kind === "floating" && <Badge tone="violet">Moves With The Active Node</Badge>}
          </span>
        }
        description={
          <>
            {g.hostname && <span className="font-mono">{g.hostname}</span>}
            {g.hostname && g.note && <span>: </span>}
            {g.note}
          </>
        }
      />
      <Table>
        <thead>
          <tr>
            <Th className="w-56">Address</Th>
            <Th className="w-28">Interface</Th>
            <Th className="w-20">Function</Th>
            <Th>Purpose</Th>
            <Th className="w-32">Source</Th>
          </tr>
        </thead>
        <tbody>
          {g.sections.map((s) => (
            <Fragment key={s.title}>
              <tr>
                <td colSpan={5} className="border-b border-line bg-surface-2/60 px-3 py-1.5">
                  <span className="text-xs font-semibold text-fg">{s.title}</span>
                  {s.note && <span className="ml-2 text-xs text-fg-muted">{s.note}</span>}
                </td>
              </tr>
              {s.rows.map((r, i) => (
                <AddressRow key={`${r.address}-${i}`} r={r} />
              ))}
            </Fragment>
          ))}
        </tbody>
      </Table>
    </Card>
  );
}

function AddressRow({ r }: { r: IPRow }) {
  return (
    <tr className="hover:bg-surface-2/40">
      <Td className="align-top">
        <div className="flex flex-wrap items-center gap-1.5">
          <AddressChip a={r.address} />
          {r.state && <Badge tone={r.state.startsWith("Held") ? "ok" : "violet"}>{r.state}</Badge>}
        </div>
      </Td>
      <Td className="align-top font-mono text-xs whitespace-nowrap text-fg-muted">{r.interface || "-"}</Td>
      <Td className="align-top">{r.nf ? <Badge tone="neutral">{r.nf}</Badge> : null}</Td>
      <Td className="min-w-72 align-top text-fg">{r.purpose}</Td>
      <Td className="align-top text-xs whitespace-nowrap text-fg-muted">{r.source}</Td>
    </tr>
  );
}

/** AddressChip shows an address in monospace on a tinted chip. */
export function AddressChip({ a }: { a: string }) {
  return (
    <span className="inline-block rounded-md border border-line bg-surface-2 px-1.5 py-0.5 font-mono text-xs whitespace-nowrap text-fg">
      {a}
    </span>
  );
}

function LinksTable({ links }: { links: IPLink[] }) {
  return (
    <Table>
      <thead>
        <tr>
          <Th className="w-28">Protocol</Th>
          <Th>Between</Th>
          <Th>Detail</Th>
          <Th className="w-32">State</Th>
          <Th>Purpose</Th>
        </tr>
      </thead>
      <tbody>
        {links.map((l, i) => (
          <tr key={`${l.kind}-${l.from_host}-${l.to_address}-${i}`} className="hover:bg-surface-2/40">
            <Td className="align-top">
              <Badge tone={l.kind === "ospf" ? "info" : l.kind === "bgp" ? "violet" : "neutral"}>{l.protocol}</Badge>
            </Td>
            <Td className="align-top">
              <div className="grid min-w-80 grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] items-center gap-x-2">
                <End host={l.from_host} address={l.from_address} />
                <ArrowRight className="size-3.5 shrink-0 text-fg-subtle" />
                <End host={l.to_host} address={l.to_address} />
              </div>
            </Td>
            <Td className="min-w-56 align-top text-xs text-fg-muted">{l.detail}</Td>
            <Td className="align-top">
              <Badge tone={linkTone(l.tone)}>{l.state}</Badge>
              <p className="mt-1 text-xs text-fg-subtle">{l.source}</p>
            </Td>
            <Td className="min-w-72 align-top text-fg">
              {l.purpose}
              {l.announces && <p className={cn("mt-1 text-xs text-fg-muted")}>Announced: {l.announces}</p>}
            </Td>
          </tr>
        ))}
      </tbody>
    </Table>
  );
}

function End({ host, address }: { host: string; address: string }) {
  return (
    <div className="min-w-0">
      <p className="text-xs font-semibold text-fg">{host}</p>
      {address && <AddressChip a={address} />}
    </div>
  );
}
