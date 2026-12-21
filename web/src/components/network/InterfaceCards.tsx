// The Network page's Interfaces tab: one card per interface (a table of
// its own: name, kind, role, state, MTU, MAC, speed, traffic, actions) and,
// inside it, a table of its addresses (what each serves, whether OSPF or
// BGP announces it) and the routes that leave through it. Long text wraps
// inside its cell; a dummy interface with a /32 per network function reads
// as one short row per address.
import { useState } from "react";
import { ArrowDown, ArrowUp, ChevronDown, ChevronRight, MoreHorizontal } from "lucide-react";
import type { Schemas } from "@/lib/api";
import { cn, fmtBytes } from "@/lib/utils";
import { listener } from "@/lib/labels";
import { masked, overlaps, transitBadge } from "@/lib/routing";
import { Badge, Button, Card, Dot, Menu, MenuItem, Tip } from "@/components/ui";

type Model = Schemas["NetworkModel"];
type Iface = Schemas["NetworkInterface"];
type Link = Schemas["NetLink"];
type State = Schemas["NetworkState"];
type Binding = Schemas["NetworkBinding"];
type Kind = Iface["kind"];
type Tone = "neutral" | "ok" | "warn" | "err" | "info" | "accent";

export const kindLabel: Record<Kind, string> = {
  ethernet: "Ethernet",
  dummy: "Dummy",
  vlan: "VLAN",
  bridge: "Bridge",
  bond: "Bond",
};

const rate = (b?: number) => (b === undefined ? "—" : `${fmtBytes(b)}/s`);

export function linkTone(l?: Link): "ok" | "warn" | "err" | "neutral" {
  if (!l) return "neutral";
  if (l.setup === "failed" || l.setup === "linger") return "err";
  if (!l.up) return "neutral";
  if (l.oper_state === "up" || l.oper_state === "unknown") return "ok";
  return "warn";
}

/* ---------- What an address is used for ---------- */

const fromWords: Record<string, string> = {
  mgmt: "the management network",
  ue: "phones (UE pools)",
  core: "the core network",
  carriers: "carrier peers",
  epdg: "the ePDG",
  aaa: "the ePDG's AAA servers",
  any: "anywhere",
  local: "this host only",
};

interface Use {
  /** Who listens: an NF (MME, AMF…) or a service name. */
  owner: string;
  /** What for: S1-MME (S1AP), SBI, Diameter… */
  roles: { label: string; detail: string }[];
}

/** uses groups an address's bindings by owner: "Open5GS MME diameter"
 * (tcp and sctp) becomes MME → Diameter (TCP 3868, SCTP 3868). */
export function uses(bindings: Binding[]): Use[] {
  const out: Use[] = [];
  for (const b of bindings) {
    // "Open5GS PCF sbi (EasyIMS)" reads PCF → SBI (HTTP/2), like "Open5GS
    // AMF sbi": who may reach it is in the detail (the core network).
    let { owner, role } = listener(b.used_by);
    if (/web UI/i.test(b.used_by)) {
      owner = "EasyOpen5GS";
      role = "Web UI";
    }
    const detail = [
      b.proto && b.ports ? `${b.proto.toUpperCase()} ${b.ports}` : "",
      b.from ? `reachable from ${fromWords[b.from] ?? b.from}` : "",
    ]
      .filter(Boolean)
      .join(", ");
    let u = out.find((x) => x.owner === owner);
    if (!u) {
      u = { owner, roles: [] };
      out.push(u);
    }
    const r = u.roles.find((x) => x.label === role);
    if (r) {
      if (detail && !r.detail.includes(detail)) r.detail += `; ${detail}`;
    } else u.roles.push({ label: role, detail });
  }
  return out;
}

/** The protocols that announce an address, from the routing plan: its /32
 * as a service address, or the connected subnet it sits in. */
export function advertisedVia(model: Model, iface: string, cidr: string): string[] {
  const r = model.routing;
  if (!r) return [];
  const ip = cidr.split("/")[0];
  const via = new Set<string>();
  for (const a of r.advertise) {
    const hit =
      a.prefix === cidr ||
      a.prefix === `${ip}/32` ||
      a.prefix === `${ip}/128` ||
      (a.kind === "interface-subnet" && a.interface === iface && a.prefix === masked(cidr)) ||
      (a.kind === "custom" && ip.includes(".") && a.prefix.includes(".") && overlaps(a.prefix, `${ip}/32`));
    if (hit) for (const v of a.via) via.add(v.toUpperCase());
  }
  return [...via];
}

/* ---------- The role of an interface ---------- */

function role(
  model: Model,
  st: State,
  name: string,
  f: Iface | undefined,
  l: Link | undefined,
): { label: string; tone: Tone; tip: string }[] {
  const out: { label: string; tone: Tone; tip: string }[] = [];
  const addrs = [
    ...(f?.addresses ?? []),
    ...(l?.addresses ?? []).filter((a) => a.scope === "global").map((a) => a.cidr),
  ].map((a) => a.split("/")[0]);
  const bs = st.bindings.filter((b) => addrs.includes(b.address));
  if (l?.kind === "tuntap" && /^ogstun/.test(name))
    out.push({
      label: "UE tunnel",
      tone: "accent",
      tip: "The UPF's tunnel device: phones' data leaves the core here. Its addresses are the gateways of the UE pools; the UPF creates it, so it isn't edited here.",
    });
  const t = transitBadge(model, name);
  if (t)
    out.push({
      label: t,
      tone: "info",
      tip: "A routed link to the core network: dynamic routing runs here and the service addresses are reached through it.",
    });
  const defaultVia = st.routes.some(
    (r) => r.interface === name && (r.destination === "0.0.0.0/0" || r.destination === "::/0"),
  );
  if (bs.some((b) => b.from === "mgmt") || (defaultVia && !t))
    out.push({
      label: "Management",
      tone: "neutral",
      tip: "The host's management side: the web UI listens here and/or the default route leaves through it.",
    });
  if (f?.kind === "dummy" && bs.some((b) => b.used_by.startsWith("Open5GS")))
    out.push({
      label: "Core service addresses",
      tone: "accent",
      tip: "A dummy interface holding one address per network function, so each can be routed to (and announced) on its own whatever link is up.",
    });
  if (bs.some((b) => b.used_by.startsWith("Chrony NTP")))
    out.push({
      label: "NTP service",
      tone: "accent",
      tip: "The time server of the base stations (the core plan's NTP service address): chrony answers NTP on UDP 123 here. Who is served is set on the Chrony page.",
    });
  return out;
}

/* ---------- The cards ---------- */

export interface InterfaceCardsProps {
  model: Model;
  st: State;
  live: Map<string, Link>;
  rates: Record<string, { rx: number; tx: number }>;
  unmanaged: Link[];
  writable: boolean;
  onEdit: (i: Iface) => void;
  onManage: (l: Link) => void;
  onToggle: (name: string) => void;
  onDelete: (name: string) => void;
}

export function InterfaceCards(p: InterfaceCardsProps) {
  const { model, st, live } = p;
  // Devices the core creates (the UPF's ogstun): shown, not edited.
  const created = st.links.filter(
    (l) => l.kind === "tuntap" && !model.interfaces.some((i) => i.name === l.name),
  );
  return (
    <div className="space-y-4">
      {model.interfaces.map((f) => (
        <InterfaceCard key={f.name} {...p} f={f} l={live.get(f.name)} name={f.name} />
      ))}
      {created.map((l) => (
        <InterfaceCard key={l.name} {...p} l={l} name={l.name} />
      ))}
      {p.unmanaged.length > 0 && (
        <div className="pt-2">
          <h2 className="label-caps mb-2 px-1">Other network ports</h2>
          <p className="mb-3 px-1 text-[12.5px] text-fg-muted">
            Physical interfaces EasyOpen5GS doesn't configure. Manage one to give it addresses or use it in a
            bond, bridge or VLAN.
          </p>
          <div className="space-y-4">
            {p.unmanaged.map((l) => (
              <InterfaceCard key={l.name} {...p} l={l} name={l.name} />
            ))}
          </div>
        </div>
      )}
    </div>
  );
}

function Fact({ label, children, className }: { label: string; children: React.ReactNode; className?: string }) {
  return (
    <div className={cn("min-w-0", className)}>
      <p className="label-caps truncate">{label}</p>
      <div className="mt-0.5 truncate text-[13px] tabular-nums">{children}</div>
    </div>
  );
}

function InterfaceCard({
  model,
  st,
  rates,
  writable,
  onEdit,
  onManage,
  onToggle,
  onDelete,
  f,
  l,
  name,
}: InterfaceCardsProps & { f?: Iface; l?: Link; name: string }) {
  const master = model.interfaces.find((x) => x.members?.includes(name))?.name;
  const roles = role(model, st, name, f, l);
  const managed = !!f;
  const unmanagedPort = !f && l?.kind === "device";
  const mtu = f?.mtu || l?.mtu;
  const mac = l?.perm_mac || l?.mac || f?.mac;

  // Addresses: the configured ones, then those the host has besides
  // (DHCP, router advertisements, the UPF's).
  const rows: { cidr: string; source: string }[] = [];
  for (const a of f?.addresses ?? []) rows.push({ cidr: a, source: "static" });
  for (const a of l?.addresses ?? []) {
    if (a.scope !== "global" || rows.some((r) => r.cidr === a.cidr)) continue;
    rows.push({
      cidr: a.cidr,
      source: a.dynamic
        ? a.family === 6
          ? "auto (SLAAC/DHCPv6)"
          : "DHCP"
        : managed
          ? "not in the settings"
          : l?.kind === "tuntap"
            ? "static"
            : "on the host",
    });
  }

  const state = !l
    ? f && !f.enabled
      ? "disabled"
      : "not created yet"
    : f && !f.enabled
      ? "disabled"
      : `${l.oper_state}${l.setup && l.setup !== "configured" ? ` · ${l.setup}` : ""}`;

  return (
    <Card className="overflow-hidden">
      {/* The interface's own row. */}
      <div className="flex flex-wrap items-start gap-x-4 gap-y-2 px-4 py-3">
        <div className="min-w-0 flex-1 basis-56 lg:w-80 lg:flex-none lg:basis-auto">
          <div className="flex flex-wrap items-center gap-1.5">
            {f ? (
              <button
                type="button"
                className="mono text-[14px] font-semibold text-fg hover:text-accent"
                onClick={() => onEdit(f)}
              >
                {name}
              </button>
            ) : (
              <span className="mono text-[14px] font-semibold text-fg">{name}</span>
            )}
            {f && <Badge>{kindLabel[f.kind]}</Badge>}
            {!f && l && <Badge>{l.kind === "tuntap" ? "Tunnel" : "Ethernet"}</Badge>}
            {roles.map((r) => (
              <Tip key={r.label} content={r.tip}>
                <span className="cursor-default">
                  <Badge tone={r.tone}>{r.label}</Badge>
                </span>
              </Tip>
            ))}
            {!f && l?.kind === "tuntap" && <Badge>created by the UPF</Badge>}
            {unmanagedPort && <Badge>not managed</Badge>}
          </div>
          {(f?.description || f?.kind === "vlan" || f?.members || master) && (
            <p className="mt-0.5 text-[12.5px] break-words text-fg-muted">
              {f?.description}
              {f?.kind === "vlan" && (
                <span className={cn(f.description && "ml-2")}>
                  VLAN {f.vlan_id} on <span className="mono">{f.parent}</span>
                </span>
              )}
              {(f?.kind === "bond" || f?.kind === "bridge") && (
                <span className={cn(f.description && "ml-2")}>
                  ports <span className="mono">{(f.members ?? []).join(", ") || "none"}</span>
                </span>
              )}
              {master && (
                <span className={cn(f?.description && "ml-2")}>
                  port of <span className="mono">{master}</span>
                </span>
              )}
            </p>
          )}
        </div>
        <div className="grid min-w-0 flex-[2] basis-[560px] lg:flex-1 lg:basis-0 grid-cols-3 gap-x-4 gap-y-2 sm:grid-cols-7">
          <Fact label="State">
            <span className="inline-flex items-center gap-1.5">
              <Dot tone={f && !f.enabled ? "neutral" : linkTone(l)} />
              <span className="truncate">{state}</span>
            </span>
          </Fact>
          <Fact label="MTU">{mtu || "—"}</Fact>
          <Fact label="MAC" className="col-span-2">
            <Tip content={mac || "No hardware address"}>
              <span className="mono block cursor-default truncate text-[12.5px]">{mac || "—"}</span>
            </Tip>
          </Fact>
          <Fact label="Speed">{l && l.speed_mbps > 0 ? `${l.speed_mbps} Mb/s` : "—"}</Fact>
          <Fact label="Receive">
            <span className="inline-flex items-center gap-1">
              <ArrowDown className="size-3 text-fg-subtle" aria-hidden />
              {rate(rates[name]?.rx)}
            </span>
          </Fact>
          <Fact label="Send">
            <span className="inline-flex items-center gap-1">
              <ArrowUp className="size-3 text-fg-subtle" aria-hidden />
              {rate(rates[name]?.tx)}
            </span>
          </Fact>
        </div>
        <div className="flex min-w-8 shrink-0 items-center justify-end">
          {writable && f && (
            <Menu
              trigger={
                <Button variant="ghost" size="sm" aria-label={`Actions for ${name}`}>
                  <MoreHorizontal className="size-4" />
                </Button>
              }
            >
              <MenuItem onSelect={() => onEdit(f)}>Edit</MenuItem>
              <MenuItem onSelect={() => onToggle(f.name)}>{f.enabled ? "Disable" : "Enable"}</MenuItem>
              <MenuItem danger onSelect={() => onDelete(f.name)}>
                {f.kind === "ethernet" ? "Stop managing" : "Delete"}
              </MenuItem>
            </Menu>
          )}
          {writable && unmanagedPort && l && (
            <Button variant="outline" size="sm" onClick={() => onManage(l)}>
              Manage
            </Button>
          )}
        </div>
      </div>

      {/* Its addresses. */}
      {master ? null : (
        <AddressTable model={model} st={st} name={name} rows={rows} f={f} tunnel={l?.kind === "tuntap"} />
      )}
      <RouteList model={model} st={st} name={name} />
    </Card>
  );
}

function AddressTable({
  model,
  st,
  name,
  rows,
  f,
  tunnel,
}: {
  model: Model;
  st: State;
  name: string;
  rows: { cidr: string; source: string }[];
  f?: Iface;
  tunnel: boolean;
}) {
  const extra: { label: string; value: string }[] = [];
  if (f?.dhcp4 || f?.dhcp6)
    extra.push({ label: "DHCP", value: f.dhcp4 && f.dhcp6 ? "IPv4 and IPv6" : f.dhcp4 ? "IPv4" : "IPv6" });
  if (f?.gateway4) extra.push({ label: "Gateway", value: f.gateway4 });
  if (f?.gateway6) extra.push({ label: "Gateway (IPv6)", value: f.gateway6 });
  if (f?.dns?.length) extra.push({ label: "DNS servers", value: f.dns.join(", ") });
  if (rows.length === 0 && extra.length === 0)
    return (
      <p className="border-t border-line bg-surface-2/40 px-4 py-2 text-[12.5px] text-fg-subtle">No addresses.</p>
    );
  const anyAdv = rows.some((r) => advertisedVia(model, name, r.cidr).length > 0) || !!model.routing;
  return (
    <div className="border-t border-line">
      <table className="w-full table-fixed border-collapse text-left text-[13px]">
        <colgroup>
          <col className="w-[38%] md:w-[300px]" />
          <col />
          {anyAdv && <col className="w-[92px] sm:w-[120px]" />}
        </colgroup>
        <thead>
          <tr className="bg-surface-2/60">
            <th className="label-caps px-4 py-1.5 font-normal">Address</th>
            <th className="label-caps px-3 py-1.5 font-normal">{tunnel ? "Gateway of" : "Used by"}</th>
            {anyAdv && <th className="label-caps px-3 py-1.5 font-normal">Advertised</th>}
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => {
            const ip = r.cidr.split("/")[0];
            const u = uses(st.bindings.filter((b) => b.address === ip));
            const adv = advertisedVia(model, name, r.cidr);
            return (
              <tr key={r.cidr} className="border-t border-line/60 align-top">
                <td className="px-4 py-1.5">
                  <span className="mono block text-[12.5px] break-all">{r.cidr}</span>
                  {r.source !== "static" && <span className="block text-[11px] text-fg-subtle">{r.source}</span>}
                </td>
                <td className="px-3 py-1.5">
                  {tunnel ? (
                    <span className="text-[12.5px] text-fg-muted">
                      phones in <span className="mono">{masked(r.cidr)}</span>
                    </span>
                  ) : u.length === 0 ? (
                    <span className="text-[12.5px] text-fg-subtle">—</span>
                  ) : (
                    <div className="flex flex-wrap gap-x-3 gap-y-1">
                      {u.map((x) => (
                        <span key={x.owner} className="inline-flex min-w-0 flex-wrap items-center gap-1">
                          <span className="rounded bg-accent-soft px-1.5 py-px text-[11.5px] font-semibold text-accent">
                            {x.owner}
                          </span>
                          {x.roles
                            .filter((ro) => ro.label)
                            .map((ro) => (
                              <Tip key={ro.label} content={`${x.owner} ${ro.label}: ${ro.detail}`}>
                                <span className="cursor-default rounded bg-surface-3 px-1.5 py-px text-[11.5px] break-words text-fg-muted">
                                  {ro.label}
                                </span>
                              </Tip>
                            ))}
                        </span>
                      ))}
                    </div>
                  )}
                </td>
                {anyAdv && (
                  <td className="px-3 py-1.5">
                    {adv.length ? (
                      <div className="flex flex-wrap gap-1">
                        {adv.map((v) => (
                          <Badge key={v} tone="info">
                            {v}
                          </Badge>
                        ))}
                      </div>
                    ) : (
                      <span className="text-[12px] text-fg-subtle">no</span>
                    )}
                  </td>
                )}
              </tr>
            );
          })}
          {extra.map((e) => (
            <tr key={e.label} className="border-t border-line/60">
              <td className="px-4 py-1.5 text-[12px] text-fg-muted">{e.label}</td>
              <td colSpan={anyAdv ? 2 : 1} className="mono px-3 py-1.5 text-[12.5px] break-all">
                {e.value}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

const protoWords: Record<string, string> = {
  ospf: "OSPF",
  bgp: "BGP",
  kernel: "Connected",
  static: "Static",
  dhcp: "DHCP",
  ra: "Router advertisement",
  boot: "Boot",
};

/** RouteList is the routes that leave through an interface: the ones the
 * settings add, the default routes and connected subnets, then a count of
 * the learned ones that opens into a list. */
function RouteList({ model, st, name }: { model: Model; st: State; name: string }) {
  const [open, setOpen] = useState(false);
  const configured = model.routes.filter((r) => r.interface === name);
  const liveRoutes = st.routes.filter((r) => r.interface === name);
  const learned = liveRoutes.filter((r) => r.protocol === "ospf" || r.protocol === "bgp");
  const basic = liveRoutes.filter(
    (r) =>
      !learned.includes(r) &&
      !configured.some((c) => c.destination === r.destination) &&
      // a UE pool appears twice (kernel + static): keep one
      !(r.protocol === "static" && liveRoutes.some((x) => x !== r && x.destination === r.destination && x.protocol === "kernel")),
  );
  if (configured.length === 0 && basic.length === 0 && learned.length === 0) return null;
  const counts = learned.reduce<Record<string, number>>((m, r) => ({ ...m, [r.protocol]: (m[r.protocol] ?? 0) + 1 }), {});
  const routeRow = (dest: string, via: string, what: string, key: string) => (
    <tr key={key} className="border-t border-line/60 align-top">
      <td className="mono px-4 py-1 text-[12.5px] break-all">{dest}</td>
      <td className="mono px-3 py-1 text-[12.5px] break-all">{via}</td>
      <td className="px-3 py-1 text-[12px] text-fg-muted">{what}</td>
    </tr>
  );
  return (
    <div className="border-t border-line">
      <table className="w-full table-fixed border-collapse text-left text-[13px]">
        <colgroup>
          <col className="w-[38%] md:w-[300px]" />
          <col />
          <col className="w-[92px] sm:w-[120px]" />
        </colgroup>
        <thead>
          <tr className="bg-surface-2/60">
            <th className="label-caps px-4 py-1.5 font-normal">Route</th>
            <th className="label-caps px-3 py-1.5 font-normal">Via</th>
            <th className="label-caps px-3 py-1.5 font-normal">Source</th>
          </tr>
        </thead>
        <tbody>
          {configured.map((r, i) =>
            routeRow(
              r.destination,
              r.gateway || "on link",
              r.purpose === "ue_pool" ? "UE pool" : r.source && r.source !== "static" ? r.source : "Settings",
              `c${i}`,
            ),
          )}
          {basic.map((r, i) =>
            routeRow(
              r.destination,
              r.gateway || (r.source ? `on link, from ${r.source}` : "on link"),
              protoWords[r.protocol] ?? r.protocol,
              `b${i}`,
            ),
          )}
          {learned.length > 0 && (
            <tr className="border-t border-line/60">
              <td colSpan={3} className="px-4 py-1">
                <button
                  type="button"
                  className="inline-flex items-center gap-1 text-[12.5px] text-accent hover:underline"
                  onClick={() => setOpen((v) => !v)}
                  aria-expanded={open}
                >
                  {open ? <ChevronDown className="size-3.5" /> : <ChevronRight className="size-3.5" />}
                  {Object.entries(counts)
                    .map(([p, n]) => `${n} learned via ${protoWords[p] ?? p}`)
                    .join(", ")}
                </button>
              </td>
            </tr>
          )}
          {open && learned.map((r, i) => routeRow(r.destination, r.gateway || "on link", protoWords[r.protocol] ?? r.protocol, `l${i}`))}
        </tbody>
      </table>
    </div>
  );
}
