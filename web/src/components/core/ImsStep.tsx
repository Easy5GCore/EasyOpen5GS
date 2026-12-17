import { useQuery } from "@tanstack/react-query";
import { Phone } from "lucide-react";
import type { components } from "@/api/schema";
import { api, unwrap } from "@/lib/api";
import { has4G, has5G } from "@/lib/core";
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

/** Next to EasyIMS: the core plan's ims sub-document (also GET/PUT
 * /core/ims for EasyIMS itself). Defaults and what saving adds (the ims and
 * xcap DNNs, routed and announced) come from the server; this step only
 * edits the fields. */
export function ImsStep({ site, set, problems }: StepProps) {
  const q = useQuery({
    queryKey: ["core-ims"],
    queryFn: () => unwrap(api.GET("/core/ims")),
  });
  const ims = site.ims;
  const err = (f: string) => fieldError(problems, f);
  const warn = (f: string) => fieldWarning(problems, f);
  const setIms = (fn: (i: IMS) => void) => set((s) => void (s.ims && fn(s.ims)));
  const nb = ims?.bgp;
  const setNb = (fn: (n: Neighbor) => void) =>
    setIms((i) => i.bgp && fn(i.bgp));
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
          <Field
            label="AAA server identity (VoWiFi)"
            hint={warn("ims.aaa_peers[0].identity")}
            error={err("ims.aaa_peers[0].identity")}
          >
            <Input
              className="mono"
              value={ims.aaa_peers?.[0]?.identity ?? ""}
              onChange={(e) =>
                setIms((i) => void (i.aaa_peers = aaaWith(i.aaa_peers, { identity: e.target.value })))
              }
            />
          </Field>
          <Field label="AAA server address" error={err("ims.aaa_peers[0].address")}>
            <Input
              className="mono"
              value={ims.aaa_peers?.[0]?.address ?? ""}
              onChange={(e) =>
                setIms((i) => void (i.aaa_peers = aaaWith(i.aaa_peers, { address: e.target.value })))
              }
            />
          </Field>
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

/** aaaWith sets the first AAA peer's fields (the form edits one; empty
 * identity and address remove it). */
function aaaWith(
  peers: { identity: string; address: string; port?: number }[] | null | undefined,
  patch: { identity?: string; address?: string },
) {
  const first = { identity: "", address: "", port: 0, ...(peers?.[0] ?? {}), ...patch }
  const rest = (peers ?? []).slice(1)
  return first.identity === "" && first.address === "" ? rest : [first, ...rest]
}
