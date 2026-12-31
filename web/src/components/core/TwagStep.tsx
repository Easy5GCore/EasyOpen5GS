import { Plus, Wifi } from "lucide-react";
import type { components } from "@/api/schema";
import { has4G } from "@/lib/core";
import { newWifiDNN, previewText, wifiDNN } from "@/lib/twag";
import { Badge, Button, Callout, Card, CardHeader, Field, Input, Switch } from "@/components/ui";
import { ListInput, NumberInput, Section, fieldError, fieldWarning } from "./parts";
import type { StepProps } from "./steps";

type TWAG = components["schemas"]["CoreTWAG"];
type S2a = components["schemas"]["CoreTWAGS2a"];

/** TWAG / Hotspot 2.0: the core plan's twag section (trusted Wi-Fi over S2a):
 * the TWAG nodes the firewall lets in, the SMF's S2a peer options and the
 * Wi-Fi data network (its own UE pool, never in OSPF). The TWAG itself is
 * deployed and driven by EasyManager; this card is the core's side. */
export function TwagStep({ site, set, problems }: StepProps) {
  const t = site.twag;
  const err = (f: string) => fieldError(problems, f);
  const warn = (f: string) => fieldWarning(problems, f);
  // Errors on a list field name an entry (twag.nodes[1]): the first one.
  const listErr = (f: string) =>
    (problems ?? []).find((p) => p.severity === "error" && (p.field === f || p.field?.startsWith(f + "[")))?.message || undefined;
  const setT = (fn: (t: TWAG) => void) =>
    set((s) => {
      s.twag ??= { enabled: false };
      fn(s.twag);
    });
  // The S2a option group is created on the first edit; all off, it is the default.
  const setS2a = (fn: (o: S2a) => void) =>
    setT((x) => {
      x.s2a ??= { replace_cross_peer: false, peer_restart_cleanup: false, path_failure_hold: 0, echo_interval: 0 };
      fn(x.s2a);
    });
  const wifi = wifiDNN(site.dnns);
  const idx = wifi ? site.dnns.findIndex((d) => d.name === wifi.name) : -1;
  const setPool = (fn: (d: (typeof site.dnns)[number]) => void) =>
    set((s) => {
      const d = s.dnns.find((x) => x.purpose === "wifi") ?? s.dnns.find((x) => x.name.toLowerCase() === "wifi");
      if (d) fn(d);
    });
  const on = t?.enabled ?? false;

  return (
    <div className="flex min-w-0 flex-col gap-4">
      <Card>
        <CardHeader
          title="TWAG / Hotspot 2.0"
          actions={
            <Switch
              checked={on}
              label="Serve Trusted Wi-Fi"
              onCheckedChange={(v) =>
                set((s) => {
                  s.twag ??= { enabled: false };
                  s.twag.enabled = v;
                  // Turning it on gives the Wi-Fi data network a pool the first time.
                  if (v && !wifiDNN(s.dnns)) s.dnns.push(newWifiDNN(s.dnns));
                })
              }
            />
          }
        />
        <div className="grid gap-4 p-4 md:grid-cols-2">
          <p className="text-sm text-fg-muted md:col-span-2">
            Trusted Wi-Fi phones (Hotspot 2.0 / Passpoint) reach this core through a TWAG over S2a. The TWAG nodes send GTP-C to the SMF and GTP-U to the UPF
            on the same addresses the ePDG uses for S2b, so the core needs no address of its own for them: it only lets the nodes in and gives their phones a
            pool. Wi-Fi calling stays on the ePDG.
          </p>
          {!has4G(site.core_type) && (
            <Callout tone="warn" title="S2a Needs 4G" className="md:col-span-2">
              The TWAG reaches the PGW over S2a, an EPC interface: a 5G-only core has no S2a sessions.
            </Callout>
          )}
          <Field
            label="TWAG Node Addresses"
            hint={
              warn("twag.nodes") ??
              "The TWAG nodes' own IPv4 addresses, one per node (the node loopbacks): each sends S2a GTP-C and GTP-U from its own address. The firewall opens the SMF's GTP-C (UDP 2123) and the UPF's GTP-U (UDP 2152) to them and nobody else. Empty: no TWAG can attach."
            }
            error={listErr("twag.nodes")}
          >
            <ListInput value={t?.nodes ?? []} placeholder="192.0.2.61, 192.0.2.62" onChange={(v) => setT((x) => void (x.nodes = v))} />
          </Field>
          <Field
            label="Replace Session Across TWAG Nodes"
            hint="Advanced. Off by default. A phone that attaches through another TWAG node keeps its old session until the new one's Gx CCR-I succeeded; then the old one is released locally."
          >
            <div className="flex h-8.5 items-center">
              <Switch
                checked={t?.s2a?.replace_cross_peer ?? false}
                label="Replace Session Across TWAG Nodes"
                onCheckedChange={(v) => setS2a((o) => void (o.replace_cross_peer = v))}
              />
            </div>
          </Field>
          <Field
            label="Clean Up After TWAG Restart"
            hint="Advanced. Off by default. A new GTP-C Restart Counter from a TWAG releases the sessions of its previous run, locally."
          >
            <div className="flex h-8.5 items-center">
              <Switch
                checked={t?.s2a?.peer_restart_cleanup ?? false}
                label="Clean Up After TWAG Restart"
                onCheckedChange={(v) => setS2a((o) => void (o.peer_restart_cleanup = v))}
              />
            </div>
          </Field>
          <Field
            label="TWAG Path Failure Hold (s)"
            hint={
              warn("twag.s2a") ??
              "Advanced. 0 = Off (no Echo Requests). Seconds an unreachable TWAG may stay silent before its sessions are released locally."
            }
            error={err("twag.s2a.path_failure_hold")}
          >
            <NumberInput value={t?.s2a?.path_failure_hold ?? 0} min={0} max={3600} onChange={(v) => setS2a((o) => void (o.path_failure_hold = v))} />
          </Field>
          <Field
            label="TWAG Echo Interval (s)"
            hint={
              warn("twag.s2a.echo_interval") ??
              "Advanced. 0 = default (60). Seconds between Echo Requests while the hold is on; below 60 the SMF logs a warning."
            }
            error={err("twag.s2a.echo_interval")}
          >
            <NumberInput value={t?.s2a?.echo_interval ?? 0} min={0} max={3600} onChange={(v) => setS2a((o) => void (o.echo_interval = v))} />
          </Field>
        </div>
      </Card>

      <Card>
        <CardHeader
          title="Wi-Fi Data Network"
          actions={wifi ? <Badge tone="info">APN: {wifi.name}</Badge> : <Badge>Not Set Up</Badge>}
        />
        <div className="grid gap-4 p-4 md:grid-cols-2">
          {!wifi ? (
            <div className="md:col-span-2">
              <p className="mb-3 text-sm text-fg-muted">
                Trusted Wi-Fi phones get their address from a pool of their own on the APN <span className="mono">wifi</span>: NATed like the internet APN,
                never in OSPF and not announced over BGP (EasyIMS does not need to reach them; Wi-Fi calling goes through the ePDG).
              </p>
              <Button onClick={() => set((s) => void s.dnns.push(newWifiDNN(s.dnns)))}>
                <Plus className="size-4" /> Add the Wi-Fi Data Network
              </Button>
              {on && (
                <p className="mt-2 text-xs text-warn">{err("dnns") ?? "The TWAG is on but the Wi-Fi data network is missing."}</p>
              )}
            </div>
          ) : (
            <>
              <Field
                label="Wi-Fi Pool"
                hint={`The pool's subnet: its own network, picked free of the other pools. ${previewText(wifi.subnet)}`}
                error={err(`dnns[${idx}].subnet`)}
              >
                <Input
                  className="mono"
                  value={wifi.subnet}
                  onChange={(e) =>
                    setPool((d) => {
                      d.subnet = e.target.value.trim();
                      d.gateway = "";
                    })
                  }
                />
              </Field>
              <Field
                label="Virtual Gateway"
                hint="The pool's first address (.1): the TWAG's virtual gateway on the access points' VLAN. The SMF never hands it out, so the first phone gets .2. Set this address as the TWAG's gateway."
                error={err(`dnns[${idx}].gateway`)}
              >
                <Input className="mono" value={wifi.gateway} onChange={(e) => setPool((d) => void (d.gateway = e.target.value.trim()))} />
              </Field>
              <Field
                label="NAT To The Internet"
                hint="On by default, like the internet APN: Wi-Fi phones leave the core NATed. Turn it off only when the pool is routed upstream."
              >
                <div className="flex h-8.5 items-center">
                  <Switch checked={wifi.nat} label="NAT To The Internet" onCheckedChange={(v) => setPool((d) => void (d.nat = v))} />
                </div>
              </Field>
              <Field
                label="Announce To BGP Neighbors"
                hint={
                  warn("dnns") ??
                  "Off by default and it should stay off: EasyIMS does not need to reach trusted Wi-Fi phones. The pool is never advertised into OSPF either way."
                }
              >
                <div className="flex h-8.5 items-center">
                  <Switch checked={wifi.announce} label="Announce To BGP Neighbors" onCheckedChange={(v) => setPool((d) => void (d.announce = v))} />
                </div>
              </Field>
              <p className="text-xs text-fg-subtle md:col-span-2">
                A subscriber uses the Wi-Fi APN once its profile has a session on <span className="mono">{wifi.name}</span>: add it on the subscriber's page
                (Sessions), or in a CSV import, or let EasyIMS ensure it (POST /link/subscribers/ims-access with dnns including{" "}
                <span className="mono">{wifi.name}</span>). The 4G and 5G phones that do not have it keep working as before.
              </p>
            </>
          )}
        </div>
      </Card>

      <Section title="What the TWAG Reaches" description="The core's addresses the TWAG nodes use.">
        <div className="p-4 text-sm text-fg-muted">
          <ul className="list-disc pl-5">
            <li>S2a (GTP-C): the SMF&apos;s GTP-C address, UDP 2123, the one the ePDG uses for S2b.</li>
            <li>S2a-U (GTP-U): the UPF&apos;s GTP-U address, UDP 2152, the one the ePDG uses for S2b-U.</li>
            <li>
              The rendered smf.yaml gets an <span className="mono">s2a</span> section only while an option above is on (Review shows it). The S2b
              section does not change.
            </li>
          </ul>
          <p className="mt-2 flex items-center gap-1 text-xs text-fg-subtle">
            <Wifi className="size-3.5" /> The TWAG&apos;s STa and RADIUS side is the AAA&apos;s (the ePDG kit), not this core&apos;s.
          </p>
        </div>
      </Section>
    </div>
  );
}
