import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Phone, Plus, Trash2 } from "lucide-react";
import type { components } from "@/api/schema";
import { api, unwrap } from "@/lib/api";
import { has4G, has5G, hostAddresses } from "@/lib/core";
import {
  Badge,
  Button,
  Callout,
  Card,
  CardHeader,
  ErrorBox,
  Field,
  Input,
  Spinner,
  Switch,
} from "@/components/ui";
import {
  ListInput,
  NumberInput,
  Section,
  fieldError,
  fieldWarning,
} from "./parts";
import type { StepProps } from "./steps";

type IMS = components["schemas"]["CoreIMS"];
type Neighbor = components["schemas"]["CoreBGPNeighbor"];
type S2b = components["schemas"]["CoreEPDGS2b"];

/** Next to EasyIMS: the core plan's ims sub-document (also GET/PUT
 * /core/ims for EasyIMS itself). Defaults and what saving adds (the ims and
 * xcap DNNs, routed and announced) come from the server; this step only
 * edits the fields. */
export function ImsStep({ site, set, problems, facts }: StepProps) {
  const q = useQuery({
    queryKey: ["core-ims"],
    queryFn: () => unwrap(api.GET("/core/ims")),
  });
  const ims = site.ims;
  const err = (f: string) => fieldError(problems, f);
  const warn = (f: string) => fieldWarning(problems, f);
  // Errors on a list field name an entry (ims.epdg_nodes[1]): the first one.
  const listErr = (f: string) =>
    (problems ?? []).find(
      (p) => p.severity === "error" && (p.field === f || p.field?.startsWith(f + "[")),
    )?.message || undefined;
  const setIms = (fn: (i: IMS) => void) => set((s) => void (s.ims && fn(s.ims)));
  const nb = ims?.bgp;
  const setNb = (fn: (n: Neighbor) => void) =>
    setIms((i) => i.bgp && fn(i.bgp));
  // The S2b peer group is created on the first edit; all off, it is the default.
  const setS2b = (fn: (o: S2b) => void) =>
    setIms((i) => {
      i.epdg_s2b ??= {
        replace_cross_peer: false,
        peer_restart_cleanup: false,
        path_failure_hold: 0,
        echo_interval: 0,
      };
      fn(i.epdg_s2b);
    });
  const fourG = has4G(site.core_type);
  const fiveG = has5G(site.core_type);
  const view = q.data?.view;

  if (!ims?.enabled) {
    return (
      <Card>
        <CardHeader title="Next to EasyIMS" />
        <div className="p-4">
          <p className="mb-3 text-sm text-fg-muted">
            Connect this core to EasyIMS for VoLTE, VoNR and VoWiFi: the ims and
            xcap data networks, the P-CSCF handed to phones, the PCRF's Rx peer,
            N5 to the PCF, BGP routes to the UE pools, and the IMS domain's DNS.
            Everything here is optional and EasyIMS can also set it through the
            API (PUT /core/ims).
          </p>
          <ErrorBox error={q.error} />
          <Button
            disabled={!q.data}
            onClick={() =>
              set((s) => {
                s.ims = structuredClone(q.data!.defaults);
              })
            }
          >
            <Phone className="size-4" /> Work next to EasyIMS
          </Button>
        </div>
      </Card>
    );
  }

  const locked = !!ims.managed_by?.startsWith("link:");
  return (
    <fieldset disabled={locked} className="flex min-w-0 flex-col gap-4">
      {locked && (
        <Callout tone="info" title="Managed by EasyIMS">
          EasyIMS sets these values through the core link, so they are read-only here (the API answers
          409 link.managed). To change them, change them on EasyIMS, or on IMS &amp; voice choose Take
          over locally (an emergency on the core) or Unlink.
        </Callout>
      )}
      <Card>
        <CardHeader
          title="Next to EasyIMS"
          actions={
            <>
              {locked && (
                <Badge tone="accent" title="EasyIMS owns site.ims while linked">
                  Managed by EasyIMS
                </Badge>
              )}
              <Switch
                checked={ims.enabled}
                label="Work next to EasyIMS"
                onCheckedChange={(v) => setIms((i) => void (i.enabled = v))}
              />
            </>
          }
        />
        {q.isLoading && <Spinner />}
        <div className="grid gap-4 p-4 md:grid-cols-2">
          <Field
            label="IMS data network"
            hint={
              warn("ims.dnn") ??
              "Saving adds it when missing: its own pool, not NATed, announced over BGP, MTU 1380."
            }
            error={err("ims.dnn")}
          >
            <Input
              className="mono"
              value={ims.dnn}
              onChange={(e) => setIms((i) => void (i.dnn = e.target.value))}
            />
          </Field>
          <Field
            label="P-CSCF addresses"
            hint={
              warn("ims.pcscf") ??
              "EasyIMS's P-CSCF, handed to phones on the IMS DNN (an IPv4 address: PCO carries addresses)."
            }
            error={
              err("ims.pcscf") ??
              (problems ?? []).find((p) => p.field.startsWith("ims.pcscf["))
                ?.message
            }
          >
            <ListInput
              value={ims.pcscf ?? []}
              onChange={(v) => setIms((i) => void (i.pcscf = v))}
              placeholder="203.0.113.14"
            />
          </Field>
          <Field
            label="EasyIMS DNS"
            hint={
              warn("ims.dns") ??
              "BIND delegates the IMS domains (private and public, for XCAP) to it with NS records."
            }
            error={err("ims.dns")}
          >
            <Input
              className="mono"
              value={ims.dns}
              placeholder="203.0.113.12"
              onChange={(e) => setIms((i) => void (i.dns = e.target.value))}
            />
          </Field>
          <Field
            label="xcap data network (Ut)"
            hint="Phones (iPhones above all) open it for supplementary services and drop off without it."
          >
            <div className="flex h-8.5 items-center">
              <Switch
                checked={ims.xcap}
                label="xcap"
                onCheckedChange={(v) => setIms((i) => void (i.xcap = v))}
              />
            </div>
          </Field>
        </div>
      </Card>

      <Card>
        <CardHeader title="Policy: Rx and N5" />
        <div className="grid gap-4 p-4 md:grid-cols-3">
          <Field
            label="P-CSCF Diameter identity (Rx)"
            hint={
              warn("ims.pcscf_identity") ??
              (fourG
                ? "The PCRF peers with it. Empty: no Rx peer."
                : "Rx needs the 4G PCRF.")
            }
            error={err("ims.pcscf_identity")}
          >
            <Input
              className="mono"
              value={ims.pcscf_identity}
              onChange={(e) =>
                setIms((i) => void (i.pcscf_identity = e.target.value))
              }
            />
          </Field>
          <Field
            label="P-CSCF Rx address"
            hint={
              warn("ims.pcscf_address") ??
              "Empty: resolved through EasyIMS's DNS."
            }
            error={err("ims.pcscf_address")}
          >
            <Input
              className="mono"
              value={ims.pcscf_address}
              onChange={(e) =>
                setIms((i) => void (i.pcscf_address = e.target.value))
              }
            />
          </Field>
          <Field label="Rx port" error={err("ims.pcscf_port")}>
            <NumberInput
              value={ims.pcscf_port}
              min={1}
              max={65535}
              onChange={(v) => setIms((i) => void (i.pcscf_port = v))}
            />
          </Field>
          <Field
            label="N5 (5G voice QoS)"
            hint={
              warn("ims.n5") ??
              (fiveG
                ? "The P-CSCF reaches the PCF through the SCP; the PCF gets the qosVoNR profile."
                : "N5 needs the 5G PCF.")
            }
          >
            <div className="flex h-8.5 items-center">
              <Switch
                checked={ims.n5}
                label="N5"
                onCheckedChange={(v) => setIms((i) => void (i.n5 = v))}
              />
            </div>
          </Field>
          <Field
            label="Metrics for EasyIMS"
            hint={
              warn("ims.share_metrics") ??
              "MME, AMF, SMF, UPF and PCF metrics on their service addresses (L3), for EasyIMS's packet core status."
            }
          >
            <div className="flex h-8.5 items-center">
              <Switch
                checked={ims.share_metrics}
                label="Metrics"
                onCheckedChange={(v) => setIms((i) => void (i.share_metrics = v))}
              />
            </div>
          </Field>
        </div>
      </Card>

      <Card>
        <CardHeader
          title="BGP to EasyIMS"
          actions={
            <Switch
              checked={!!nb}
              label="BGP to EasyIMS"
              onCheckedChange={(v) =>
                setIms(
                  (i) =>
                    void (i.bgp = v
                      ? structuredClone(
                          q.data?.defaults.bgp ?? {
                            address: "",
                            remote_asn: 65010,
                            description: "EasyIMS",
                            bfd: true,
                            multihop: 0,
                            password_set: false,
                          },
                        )
                      : undefined),
                )
              }
            />
          }
        />
        <p className="px-4 pt-4 text-sm text-fg-muted">
          The UE pools of the announced DNNs go to EasyIMS over BGP only, never
          into OSPF; nothing is accepted from it. NAT never applies toward
          EasyIMS.
          {view && view.announced.length > 0 && (
            <>
              {" "}
              Announced:{" "}
              <span className="mono">{view.announced.join(", ")}</span>.
            </>
          )}
        </p>
        {nb && (
          <div className="grid gap-4 p-4 md:grid-cols-4">
            <Field
              label="EasyIMS address"
              hint={warn("ims.bgp.address")}
              error={err("ims.bgp.address")}
            >
              <Input
                className="mono"
                value={nb.address}
                onChange={(e) =>
                  setNb((n) => void (n.address = e.target.value))
                }
              />
            </Field>
            <Field label="EasyIMS AS" error={err("ims.bgp.remote_asn")}>
              <NumberInput
                value={nb.remote_asn}
                min={1}
                max={4294967295}
                onChange={(v) => setNb((n) => void (n.remote_asn = v))}
              />
            </Field>
            <Field label="BFD" hint="Fast failure detection.">
              <div className="flex h-8.5 items-center">
                <Switch
                  checked={nb.bfd}
                  label="BFD"
                  onCheckedChange={(v) => setNb((n) => void (n.bfd = v))}
                />
              </div>
            </Field>
            <Field
              label="Local AS"
              hint={`This core: AS ${site.bgp?.asn ?? view?.local_asn ?? 65030}${view?.peer_address ? `, from ${view.peer_address}` : ""}.`}
            >
              <Input className="mono" value={String(site.bgp?.asn ?? view?.local_asn ?? 65030)} readOnly disabled aria-label="Local AS" />
            </Field>
            <Field
              label="Multihop (hops)"
              hint={
                bgpMultihopError(nb) ??
                "0: EasyIMS is on a subnet this host is connected to. 2 to 255: EasyIMS is that many routed hops away (eBGP multihop; the TTL of the session), which needs an update source."
              }
              error={err("ims.bgp.multihop") ?? bgpMultihopError(nb)}
            >
              <NumberInput
                value={nb.multihop}
                min={0}
                max={255}
                onChange={(v) => setNb((n) => void (n.multihop = v))}
              />
            </Field>
            <Field
              label="Update source"
              hint="The local IPv4 address the BGP session comes from: EasyIMS peers with this address. Pick one of this host's addresses (a BGP loopback you added on the Network page is listed too) or type one. Required with multihop."
              error={err("ims.bgp.update_source") ?? bgpUpdateSourceError(nb)}
            >
              <Input
                className="mono"
                list="bgp-update-sources"
                value={nb.update_source ?? ""}
                placeholder="10.10.51.47"
                onChange={(e) =>
                  setNb((n) => void (n.update_source = e.target.value.trim() || undefined))
                }
              />
              <datalist id="bgp-update-sources">
                {hostAddresses(facts).map((a) => (
                  <option key={a.cidr + a.iface} value={a.ip}>
                    {a.iface}
                  </option>
                ))}
              </datalist>
            </Field>
            <p className="text-xs text-fg-subtle md:col-span-4">
              With multihop, EasyIMS and this core peer loopback to loopback. Create
              the loopback on the{" "}
              <Link to="/network" className="underline">
                Network page
              </Link>
              : add a dummy interface (for example <span className="mono">dummy-bgp</span>)
              with a /32 address, advertise it in OSPF, then pick that address as the
              update source here.
            </p>
          </div>
        )}
      </Card>

      <Section
        title="Advanced: SMS, VoWiFi and EasyIMS networks"
        description="SMS over IMS, the ePDG's AAA server, prefixes reached without NAT."
      >
        <div className="grid gap-4 md:grid-cols-3">
          <Field
            label="SMSC SIP URI"
            hint={warn("ims.sms_over_ims") ?? "HSS sms_over_ims; empty: not offered."}
            error={err("ims.sms_over_ims")}
          >
            <Input
              className="mono"
              value={ims.sms_over_ims}
              onChange={(e) => setIms((i) => void (i.sms_over_ims = e.target.value))}
            />
          </Field>
          <div className="md:col-span-3">
            <AaaPeers
              peers={ims.aaa_peers ?? []}
              onChange={(v) => setIms((i) => void (i.aaa_peers = v))}
              err={err}
              warn={warn}
            />
          </div>
          <Field
            label="ePDG address (VoWiFi)"
            hint={
              warn("ims.epdg") ??
              "The ePDG's SWu address. BIND answers epdg.epc.mnc<MNC>.mcc<MCC>.pub.3gppnetwork.org with it, so phones find the ePDG."
            }
            error={err("ims.epdg")}
          >
            <Input
              className="mono"
              value={ims.epdg ?? ""}
              placeholder="203.0.113.50"
              onChange={(e) => setIms((i) => void (i.epdg = e.target.value.trim()))}
            />
          </Field>
          <Field
            label="ePDG Node Addresses"
            hint="Optional. The addresses of the individual ePDG nodes: each sends S2b GTP-C and GTP-U (and asks DNS) from its own address. The firewall and BIND let them in next to the ePDG address. Leave empty for one ePDG."
            error={listErr("ims.epdg_nodes")}
          >
            <ListInput
              value={ims.epdg_nodes ?? []}
              onChange={(v) => setIms((i) => void (i.epdg_nodes = v))}
            />
          </Field>
          <Field
            label="Extra ePDG SWu Addresses"
            hint={
              warn("ims.epdg_swu") ??
              "Optional. More addresses the ePDG name answers with (one A record each, next to the ePDG address). Add them only once the ePDG serves them."
            }
            error={listErr("ims.epdg_swu")}
          >
            <ListInput
              value={ims.epdg_swu ?? []}
              onChange={(v) => setIms((i) => void (i.epdg_swu = v))}
            />
          </Field>
          <Field
            label="Replace Session Across ePDG Nodes"
            hint={
              "Advanced. Off by default. A phone that attaches through another ePDG node keeps its old session until the new one's Gx CCR-I succeeded; then the old one is released locally."
            }
          >
            <div className="flex h-8.5 items-center">
              <Switch
                checked={ims.epdg_s2b?.replace_cross_peer ?? false}
                label="Replace Session Across ePDG Nodes"
                onCheckedChange={(v) => setS2b((o) => void (o.replace_cross_peer = v))}
              />
            </div>
          </Field>
          <Field
            label="Clean Up After ePDG Restart"
            hint="Advanced. Off by default. A new GTP-C Restart Counter from an ePDG releases the sessions of its previous run, locally."
          >
            <div className="flex h-8.5 items-center">
              <Switch
                checked={ims.epdg_s2b?.peer_restart_cleanup ?? false}
                label="Clean Up After ePDG Restart"
                onCheckedChange={(v) => setS2b((o) => void (o.peer_restart_cleanup = v))}
              />
            </div>
          </Field>
          <Field
            label="ePDG Path Failure Hold (s)"
            hint={
              warn("ims.epdg_s2b") ??
              "Advanced. 0 = Off (no Echo Requests). Seconds an unreachable ePDG may stay silent before its sessions are released locally."
            }
            error={err("ims.epdg_s2b.path_failure_hold")}
          >
            <NumberInput
              value={ims.epdg_s2b?.path_failure_hold ?? 0}
              min={0}
              max={3600}
              onChange={(v) => setS2b((o) => void (o.path_failure_hold = v))}
            />
          </Field>
          <Field
            label="ePDG Echo Interval (s)"
            hint={
              warn("ims.epdg_s2b.echo_interval") ??
              "Advanced. 0 = default (60). Seconds between Echo Requests while the hold is on; below 60 the SMF logs a warning."
            }
            error={err("ims.epdg_s2b.echo_interval")}
          >
            <NumberInput
              value={ims.epdg_s2b?.echo_interval ?? 0}
              min={0}
              max={3600}
              onChange={(v) => setS2b((o) => void (o.echo_interval = v))}
            />
          </Field>
          <Field
            label="EasyIMS networks"
            hint="Prefixes UE traffic reaches without NAT (EasyIMS's addresses above always are)."
          >
            <ListInput
              value={ims.networks ?? []}
              onChange={(v) => setIms((i) => void (i.networks = v))}
            />
          </Field>
        </div>
      </Section>

      {view && (
        <Callout tone="info" title="What EasyIMS configures on its side">
          <ul className="list-disc pl-5 text-sm">
            <li>
              Realm <span className="mono">{view.realm}</span>
              {view.pcrf_identity && (
                <>
                  ; PCRF <span className="mono">{view.pcrf_identity}</span> at{" "}
                  <span className="mono">
                    {view.pcrf_address}:{view.pcrf_port}
                  </span>
                  {!view.pcrf_reachable &&
                    " (host-local in L2: the PCRF connects out)"}
                </>
              )}
            </li>
            {view.scp_name && (
              <li>
                N5: SCP <span className="mono">{view.scp_name}</span> (
                {view.scp_address}), PCF{" "}
                <span className="mono">{view.pcf_name}</span> (
                {view.pcf_address})
              </li>
            )}
            {view.local_asn > 0 && (
              <li>
                BGP: AS {view.local_asn}
                {view.peer_address && (
                  <>
                    {" "}
                    at <span className="mono">{view.peer_address}</span>
                  </>
                )}
              </li>
            )}
          </ul>
        </Callout>
      )}
    </fieldset>
  );
}

const MAX_AAA_PEERS = 4;

/** bgpMultihopError mirrors validate.go's multihop checks for the neighbor. */
function bgpMultihopError(n: Neighbor): string | undefined {
  if (n.multihop === 0) return undefined;
  if (n.multihop < 2 || n.multihop > 255)
    return "Multihop must be 0 (connected) or 2 to 255 hops.";
  if (!n.update_source)
    return "A multihop neighbor needs an update source (a local address).";
  return undefined;
}

/** bgpUpdateSourceError mirrors validate.go's update-source format check. */
function bgpUpdateSourceError(n: Neighbor): string | undefined {
  const u = n.update_source;
  if (!u) return undefined;
  const ok =
    /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.test(u) &&
    u.split(".").every((x) => Number(x) <= 255);
  return ok ? undefined : `Update source "${u}" is not an IPv4 address.`;
}

type AAAPeer = components["schemas"]["CoreAAAPeer"];

/** AaaPeers lists, edits, adds and removes every AAA server of the ePDG
 * (the model allows four). Each is a Diameter peer of the HSS (SWx) and
 * the SMF (S6b). */
function AaaPeers({
  peers,
  onChange,
  err,
  warn,
}: {
  peers: AAAPeer[];
  onChange: (v: AAAPeer[]) => void;
  err: (f: string) => string | undefined;
  warn: (f: string) => string | undefined;
}) {
  const edit = (k: number, patch: Partial<AAAPeer>) =>
    onChange(peers.map((p, j) => (j === k ? { ...p, ...patch } : p)));
  return (
    <div className="space-y-3">
      <div className="flex items-center justify-between">
        <div>
          <div className="text-sm font-medium">AAA servers (VoWiFi)</div>
          <p className="text-xs text-fg-subtle">
            The ePDG's AAA servers. The HSS (SWx) and the SMF (S6b) peer with each
            one over Diameter; up to {MAX_AAA_PEERS}. None: no VoWiFi peers.
          </p>
        </div>
        <Button
          size="sm"
          disabled={peers.length >= MAX_AAA_PEERS}
          onClick={() =>
            onChange([...peers, { identity: "", address: "", port: 3868 }])
          }
        >
          <Plus /> Add AAA server
        </Button>
      </div>
      {peers.length === 0 && (
        <p className="text-sm text-fg-muted">No AAA server: VoWiFi peers are off.</p>
      )}
      {peers.map((p, k) => (
        <div key={k} className="grid gap-4 md:grid-cols-[2fr_1fr_8rem_auto]">
          <Field
            label={`AAA server ${k + 1} identity`}
            hint={
              warn(`ims.aaa_peers[${k}].identity`) ??
              "Its Diameter identity (a host name), for example aaa.epc.mnc001.mcc001.3gppnetwork.org."
            }
            error={err(`ims.aaa_peers[${k}].identity`)}
          >
            <Input
              className="mono"
              value={p.identity}
              onChange={(e) => edit(k, { identity: e.target.value })}
            />
          </Field>
          <Field
            label="Address"
            hint="Its IPv4 address (freeDiameter ConnectTo)."
            error={err(`ims.aaa_peers[${k}].address`)}
          >
            <Input
              className="mono"
              value={p.address}
              onChange={(e) => edit(k, { address: e.target.value.trim() })}
            />
          </Field>
          <Field
            label="Port"
            hint="Diameter port; 0 means 3868."
            error={err(`ims.aaa_peers[${k}].port`)}
          >
            <NumberInput
              value={p.port ?? 0}
              min={0}
              max={65535}
              onChange={(v) => edit(k, { port: v })}
            />
          </Field>
          <div className="flex items-end">
            <Button
              size="sm"
              aria-label={`Remove AAA server ${k + 1}`}
              onClick={() => onChange(peers.filter((_, j) => j !== k))}
            >
              <Trash2 /> Remove
            </Button>
          </div>
        </div>
      ))}
    </div>
  );
}
