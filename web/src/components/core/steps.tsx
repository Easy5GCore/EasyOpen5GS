import { useEffect, useRef, useState } from "react";
import { useMutation } from "@tanstack/react-query";
import {
  Cable,
  Cpu,
  Gauge,
  Globe,
  Plus,
  RefreshCw,
  Route,
  Trash2,
} from "lucide-react";
import { avoidQuery, cpuListNeedsHelp, socketNote, whySuggest, type CpuSuggestion } from "@/lib/cpusuggest";
import {
  api,
  unwrap,
  type CoreBinding as Binding,
  type CoreDNSRecord as DNSRecord,
  type CoreHostFacts as HostFacts,
  type CoreL3 as L3,
  type CoreL2PerNF as PerNF,
  type CoreProblem as Problem,
  type CoreSpeedTest as SpeedTest,
  type CoreSite as Site,
  type CoreSGWU as SGWU,
  type CoreUPF as UPF,
} from "@/lib/api";
import {
  blockSize,
  cidrIP,
  coreTypes,
  enabledNFs,
  firstHost,
  has4G,
  has5G,
  hostAddresses,
  imsDNN,
  inPrefix,
  maskedCIDR,
  mgmtBinding,
  l2Clash,
  neededRan,
  newDNN,
  nfInfo,
  nfRoles,
  parseCIDR,
  parseIPv4,
  suggestAddress,
  withRanBindings,
  type CoreType,
  type RanIf,
} from "@/lib/core";
import { speedTestURLs } from "@/lib/speedserver";
import { cn } from "@/lib/utils";
import {
  Badge,
  Button,
  Callout,
  Card,
  CardHeader,
  ErrorBox,
  Field,
  Input,
  Select,
  Spinner,
  Switch,
  Table,
  Td,
  Th,
} from "@/components/ui";
import {
  ChoiceTile,
  fieldError,
  fieldWarning,
  Help,
  ListInput,
  NumberInput,
  Section,
  TermBadge,
} from "@/components/core/parts";
import { IPerfCard } from "@/components/core/IPerfCard";
import { ExtraPLMNsCard } from "@/components/core/ExtraPLMNs";
import { CombinedAttachCard } from "@/components/core/CombinedAttachCard";

// Dummy interfaces the core creates in L3 mode (one per function, plus BIND's and the NTP
// service's, and the single eo5gs0 of older versions): never offered as a RAN or transit interface.
const CORE_DUMMIES = new Set(
  [
    "mme", "sgwc", "sgwu", "smf", "upf", "hss", "pcrf", "nrf", "scp", "amf", "ausf", "udm", "udr", "pcf", "nssf", "bsf", "dns", "ntp",
  ].map((n) => `dummy-${n}`).concat("eo5gs0"),
);

/** The service rows after the functions' in the address tables: BIND, then the NTP service. */
const SERVICE_ROWS = {
  dns: {
    title: "BIND (DNS)",
    field: "dns_address",
    terms: ["DNS 53"],
    help: "The core's DNS server: EasyIMS, the ePDG and DNS clients ask it for the core's names.",
  },
  ntp: {
    title: "NTP service",
    field: "ntp_address",
    terms: ["NTP 123"],
    help: "The time server of the base stations: point the eNodeBs' and gNodeBs' NTP at this address. chrony serves it (Chrony page); the firewall opens UDP 123 (and TCP 4460 for NTS) here. Optional: clear it to serve no time.",
  },
} as const;
type ServiceRow = keyof typeof SERVICE_ROWS;
const isCoreDummy = (name: string) => CORE_DUMMIES.has(name);

export type StepProps = {
  site: Site;
  set: (fn: (s: Site) => void) => void;
  problems: Problem[] | null;
  facts?: HostFacts;
  writable: boolean;
};

const typeIcon: Record<CoreType, React.ReactNode> = {
  "4g": <span className="text-[11px] font-bold">4G</span>,
  "5g": <span className="text-[11px] font-bold">5G</span>,
  both: <span className="text-[11px] font-bold">4G·5G</span>,
};

/* ---------- 1. Core ---------- */

export function CoreStep({ site, set, problems, facts }: StepProps) {
  const id = site.identity;
  const ct = site.core_type;
  const err = (f: string) => fieldError(problems, f);
  const mnc = id.mnc || "…";
  const setType = (v: CoreType) =>
    set((s) => {
      s.core_type = v;
      s.network = withRanBindings(s, facts).network;
      // Going to 4G + 5G with N3 on the S1-U address: propose a second one.
      const l2 = s.network.l2;
      if (l2Clash(s) && l2?.n3) {
        const used = [l2.s1mme?.address, l2.s1u?.address, l2.n2?.address].filter(Boolean) as string[];
        l2.n3 = { ...l2.n3, address: suggestAddress(facts, l2.n3.interface, used) };
      }
      if (has5G(v) && !s.identity.slices?.length) s.identity.slices = [{ sst: 1, sd: "" }];
    });
  return (
    <div className="space-y-4">
      <Card>
        <CardHeader
          title="Core type"
          description="Which radio generations this core serves. It decides which Open5GS network functions run; the others stay stopped."
        />
        <div className="grid gap-3 p-4 md:grid-cols-3" role="radiogroup" aria-label="Core type">
          {coreTypes.map((t) => (
            <ChoiceTile
              key={t.value}
              name="core-type"
              checked={ct === t.value}
              onSelect={() => setType(t.value)}
              icon={typeIcon[t.value]}
              title={t.title}
              text={t.text}
              footer={
                <span className="text-[11.5px] text-fg-subtle">
                  {enabledNFs(t.value).length} network functions
                </span>
              }
            />
          ))}
        </div>
      </Card>

      <Card>
        <CardHeader
          title="Network identity"
          description="The PLMN (country and operator code) and the names phones see. They must match your SIM cards."
        />
        <div className="grid gap-4 p-4 sm:grid-cols-2">
          <Field
            label="MCC"
            hint="Mobile Country Code: 3 digits. 999 and 001 are reserved for test networks."
            error={err("identity.mcc")}
          >
            <Input
              className="mono"
              value={id.mcc}
              maxLength={3}
              inputMode="numeric"
              aria-invalid={!!err("identity.mcc") || undefined}
              onChange={(e) => set((s) => void (s.identity.mcc = e.target.value.replace(/\D/g, "")))}
            />
          </Field>
          <Field
            label="MNC"
            hint="Mobile Network Code: 2 or 3 digits for the operator. Leading zeros count (01 and 001 differ)."
            error={err("identity.mnc")}
          >
            <Input
              className="mono"
              value={id.mnc}
              maxLength={3}
              inputMode="numeric"
              aria-invalid={!!err("identity.mnc") || undefined}
              onChange={(e) => set((s) => void (s.identity.mnc = e.target.value.replace(/\D/g, "")))}
            />
          </Field>
          <Field
            label="Tracking area codes (TAC)"
            hint="The area numbers your eNodeBs and gNodeBs broadcast, comma-separated. Phones in other areas are refused."
            error={err("identity.tacs") ?? (problems ?? []).find((p) => p.field.startsWith("identity.tacs["))?.message}
          >
            <ListInput
              value={(id.tacs ?? []).map(String)}
              onChange={(v) =>
                set(
                  (s) =>
                    void (s.identity.tacs = v
                      .map((x) => parseInt(x, 10))
                      .filter((n) => !Number.isNaN(n))),
                )
              }
              placeholder="1"
            />
          </Field>
          <div />
          <Field
            label="Network name"
            hint="The operator name phones show, sent by the MME and AMF when a phone attaches."
            error={err("identity.network_full")}
          >
            <Input
              value={id.network_full}
              maxLength={64}
              onChange={(e) => set((s) => void (s.identity.network_full = e.target.value))}
            />
          </Field>
          <Field
            label="Short network name"
            hint="The short form, for phones with little room in the status bar."
            error={err("identity.network_short")}
          >
            <Input
              value={id.network_short}
              maxLength={64}
              onChange={(e) => set((s) => void (s.identity.network_short = e.target.value))}
            />
          </Field>
        </div>
        <div className="border-t border-line px-4 py-3 text-[12.5px] text-fg-muted">
          PLMN <span className="mono text-fg">{id.mcc || "…"}-{mnc}</span>: your
          SIMs' IMSIs must start with{" "}
          <span className="mono text-fg">
            {id.mcc || "…"}
            {mnc}
          </span>
          , the MCC followed by the MNC.
        </div>
      </Card>

      <ExtraPLMNsCard site={site} set={set} problems={problems} />

      {has4G(ct) && <CombinedAttachCard site={site} set={set} problems={problems} />}

      <Section
        title="Advanced: core identifiers and slices"
        description="Keep the defaults unless this core shares the network with another MME or AMF, or your gNodeBs use other slices."
      >
        <div className="grid gap-4 p-4 sm:grid-cols-3">
          {has4G(ct) && (
            <>
              <Field
                label="MME group ID"
                hint="MMEGI, 0–65535. With the MME code it forms the GUMMEI, the identity of this MME towards eNodeBs and phones."
                error={err("identity.mme_gid")}
              >
                <NumberInput
                  value={id.mme_gid}
                  min={0}
                  max={65535}
                  onChange={(v) => set((s) => void (s.identity.mme_gid = v))}
                />
              </Field>
              <Field
                label="MME code"
                hint="MMEC, 0–255: tells this MME apart from others in the same group."
                error={err("identity.mme_code")}
              >
                <NumberInput
                  value={id.mme_code}
                  min={0}
                  max={255}
                  onChange={(v) => set((s) => void (s.identity.mme_code = v))}
                />
              </Field>
              <div className="hidden sm:block" />
            </>
          )}
          {has5G(ct) && (
            <>
              <Field
                label="AMF region ID"
                hint="0–255. Region, set and pointer form the GUAMI, the identity of this AMF towards gNodeBs and phones."
                error={err("identity.amf_region")}
              >
                <NumberInput
                  value={id.amf_region}
                  min={0}
                  max={255}
                  onChange={(v) => set((s) => void (s.identity.amf_region = v))}
                />
              </Field>
              <Field
                label="AMF set ID"
                hint="0–1023. AMFs of one set can take over each other's phones."
                error={err("identity.amf_set")}
              >
                <NumberInput
                  value={id.amf_set}
                  min={0}
                  max={1023}
                  onChange={(v) => set((s) => void (s.identity.amf_set = v))}
                />
              </Field>
              <Field
                label="AMF pointer"
                hint="0–63: tells AMFs of the same set apart."
                error={err("identity.amf_pointer")}
              >
                <NumberInput
                  value={id.amf_pointer}
                  min={0}
                  max={63}
                  onChange={(v) => set((s) => void (s.identity.amf_pointer = v))}
                />
              </Field>
            </>
          )}
        </div>
        {has5G(ct) && <SlicesEditor site={site} set={set} problems={problems} />}
      </Section>
    </div>
  );
}

function SlicesEditor({ site, set, problems }: Pick<StepProps, "site" | "set" | "problems">) {
  const slices = site.identity.slices ?? [];
  return (
    <div className="border-t border-line px-4 py-3">
      <div className="mb-2 flex items-center gap-2">
        <p className="text-xs font-medium text-fg-muted">Network slices (S-NSSAI)</p>
        <Help>
          A slice is a logical network inside the core. SST (Slice/Service Type)
          says what it is for: 1 mobile broadband, 2 low latency, 3 IoT. SD
          (Slice Differentiator) is optional, 6 hex digits, to tell slices of
          one type apart. Your gNodeBs and subscribers must use the same slices.
        </Help>
      </div>
      <ErrorBox error={fieldError(problems, "identity.slices")} className="mb-2" />
      <div className="space-y-2">
        {slices.map((sl, i) => {
          const e =
            fieldError(problems, `identity.slices[${i}].sst`) ??
            fieldError(problems, `identity.slices[${i}].sd`) ??
            fieldError(problems, `identity.slices[${i}]`);
          return (
            <div key={i}>
              <div className="flex items-center gap-2">
                <span className="w-10 text-xs text-fg-subtle">SST</span>
                <NumberInput
                  className="w-24"
                  value={sl.sst}
                  min={1}
                  max={255}
                  onChange={(v) => set((s) => void (s.identity.slices[i].sst = v))}
                />
                <span className="w-8 pl-2 text-xs text-fg-subtle">SD</span>
                <Input
                  className="mono w-36"
                  value={sl.sd}
                  maxLength={6}
                  placeholder="none"
                  onChange={(e) =>
                    set((s) => void (s.identity.slices[i].sd = e.target.value.trim().toLowerCase()))
                  }
                />
                <Button
                  size="icon"
                  variant="ghost"
                  disabled={slices.length <= 1}
                  aria-label="Remove slice"
                  onClick={() => set((s) => void s.identity.slices.splice(i, 1))}
                >
                  <Trash2 className="size-4" />
                </Button>
              </div>
              {e && <p className="mt-1 text-xs text-err">{e}</p>}
            </div>
          );
        })}
      </div>
      <Button
        size="sm"
        variant="outline"
        className="mt-2"
        onClick={() =>
          set((s) => void (s.identity.slices = [...(s.identity.slices ?? []), { sst: 1, sd: "" }]))
        }
      >
        <Plus className="size-3.5" /> Add slice
      </Button>
    </div>
  );
}

/* ---------- 2. Networking ---------- */

export function NetworkingStep(p: StepProps) {
  const { site, set, facts } = p;
  const mode = site.network.mode;
  return (
    <div className="space-y-4">
      <Card>
        <CardHeader
          title="How the base stations reach the core"
          description="Pick how the core's RAN-facing addresses are reachable. You can switch later; each deploy moves the listeners."
        />
        <div className="grid gap-3 p-4 md:grid-cols-2" role="radiogroup" aria-label="Networking mode">
          <ChoiceTile
            name="net-mode"
            checked={mode === "l3"}
            onSelect={() =>
              set((s) => {
                s.network.mode = "l3";
                if (!s.network.l3) {
                  s.network.l3 = {
                    transit_interface: "",
                    transit_address: "",
                    area: "0.0.0.0",
                    block: "",
                    nf_addresses: {},
                    ospf_priority: 0,
                    hello: 10,
                    dead: 40,
                    mtu_ignore: false,
                    auth: "none",
                    source_nf: "scp",
                  };
                }
              })
            }
            icon={<Route />}
            title="L3 — routed"
            text="Every network function gets its own /32 address on this host, advertised into OSPF over a transit link to your router. Suits networks that route everything and labs with several cores."
            footer={<Badge tone="ok">default · needs an OSPF router</Badge>}
          />
          <ChoiceTile
            name="net-mode"
            checked={mode === "l2"}
            onSelect={() =>
              set((s) => {
                const fromL3 = s.network.mode !== "l2";
                s.network.mode = "l2";
                s.network = withRanBindings(s, facts).network;
                // A new L2 plan gives every function its own address (the older fixed bindings stay for saved plans).
                if (fromL3 && s.network.l2 && !s.network.l2.per_nf) s.network.l2.per_nf = newPerNF(facts);
              })
            }
            icon={<Cable />}
            title="L2 — simple (alternative)"
            text="Every function gets its own address on one interface of this host, in one subnet your router already routes. No OSPF, no BGP: the router needs only that connected subnet and a static route for each UE pool via the UPF's address."
            footer={<Badge>no OSPF router needed</Badge>}
          />
        </div>
      </Card>
      {mode === "l2" && <L2Addressing {...p} />}
      {mode === "l2" ? site.network.l2?.per_nf ? <PerNFForm {...p} /> : <L2Form {...p} /> : <L3Form {...p} />}
    </div>
  );
}

const NEW = "__new";

/** newPerNF starts the per-NF plan on the management interface and its subnet; the start address is left for the operator. */
function newPerNF(facts?: HostFacts): PerNF {
  const m = mgmtBinding(facts);
  return { interface: m.interface, subnet: maskedCIDR(m.address), start: "", nf_addresses: {}, dns_address: "", ntp_address: "" };
}

/** L2Addressing picks how L2 addresses the functions: one address each (recommended), or the older fixed bindings. */
function L2Addressing({ site, set, facts }: StepProps) {
  const per = !!site.network.l2?.per_nf;
  return (
    <Card>
      <CardHeader
        title="How the functions are addressed"
        description="In L2 the functions can each have an address of their own on this host's interface (as in L3, but without OSPF), or keep the older layout. Saved plans keep their layout until you switch."
      />
      <div className="grid gap-3 p-4 md:grid-cols-2" role="radiogroup" aria-label="L2 addressing">
        <ChoiceTile
          name="l2-addressing"
          checked={per}
          onSelect={() =>
            set((s) => {
              s.network.l2 = { ...(s.network.l2 ?? {}), per_nf: s.network.l2?.per_nf ?? newPerNF(facts) };
            })
          }
          title="An address per function (recommended)"
          text="Every function listens on its own address in one subnet, so the eNodeBs, gNodeBs, EasyIMS and the ePDG reach each one directly. The router holds the subnet as a connected network plus a static route per UE pool."
          footer={<Badge tone="ok">same addresses as L3 · ePDG works</Badge>}
        />
        <ChoiceTile
          name="l2-addressing"
          checked={!per}
          onSelect={() =>
            set((s) => {
              if (s.network.l2) delete s.network.l2.per_nf;
              s.network = withRanBindings(s, facts).network;
            })
          }
          title="Fixed addresses (older layout)"
          text="Functions talk on loopback inside this host; only S1-MME, S1-U, N2, N3 and the IMS-facing address are on the interface. An external ePDG cannot reach the SMF, UPF or HSS in this layout."
          footer={<Badge tone="warn">no external ePDG</Badge>}
        />
      </div>
    </Card>
  );
}

/** PerNFForm edits the L2 plan with an address per function: interface, subnet, start, and the table of addresses. */
function PerNFForm({ site, set, problems, facts, writable }: StepProps) {
  const pn = site.network.l2!.per_nf!;
  const err = (f: string) => fieldError(problems, `network.l2.per_nf.${f}`);
  const nfs = enabledNFs(site.core_type);
  const setPN = (fn: (l: PerNF) => void) => set((s) => fn(s.network.l2!.per_nf!));
  const ifaces = (facts?.interfaces ?? []).filter((i) => i.name !== "lo" && !isCoreDummy(i.name) && i.name !== "ogstun");
  const [allocProblems, setAllocProblems] = useState<Problem[]>([]);
  const alloc = useMutation({
    mutationFn: (keep: Record<string, string>) =>
      unwrap(
        api.POST("/core/allocate", {
          body: { block: pn.subnet, start: pn.start, core_type: site.core_type as CoreType, keep },
        }),
      ),
    onSuccess: (r) => {
      setAllocProblems(r.problems ?? []);
      setPN((l) => {
        l.nf_addresses = { ...r.addresses };
        l.dns_address = r.dns_address;
        l.ntp_address = r.ntp_address;
      });
    },
  });
  // Adds the NTP service address to a plan that has none (saved before the
  // NTP service existed): the next free address after the others.
  const addNTP = useMutation({
    mutationFn: () =>
      unwrap(
        api.POST("/core/allocate", {
          body: { block: pn.subnet, start: pn.start, core_type: site.core_type as CoreType, keep: pn.nf_addresses ?? {}, dns_address: pn.dns_address || undefined },
        }),
      ),
    onSuccess: (r) => setPN((l) => void (l.ntp_address = r.ntp_address)),
  });
  const ready = !!parseCIDR(pn.subnet) && !!parseIPv4(pn.start) && inPrefix(pn.start, pn.subnet);
  // Hand out the addresses when the subnet, the start or the core type change.
  const key = `${pn.subnet}|${pn.start}|${site.core_type}`;
  const last = useRef<string>("");
  useEffect(() => {
    if (!writable || !ready || last.current === key) return;
    const inBlock = Object.fromEntries(
      Object.entries(pn.nf_addresses ?? {}).filter(([nf, ip]) => nfs.includes(nf) && inPrefix(ip, pn.subnet)),
    );
    if (nfs.every((nf) => inBlock[nf]) && pn.dns_address) {
      last.current = key;
      return;
    }
    const t = setTimeout(() => {
      last.current = key;
      alloc.mutate(inBlock);
    }, 400);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, writable]);
  const addrs = nfs.map((nf) => pn.nf_addresses?.[nf]).filter(Boolean) as string[];
  const used = [...addrs, ...(pn.dns_address ? [pn.dns_address] : []), ...(pn.ntp_address ? [pn.ntp_address] : [])];
  const upf = pn.nf_addresses?.upf;
  return (
    <div className="space-y-4">
      <Card>
        <CardHeader
          title="The subnet the functions live in"
          description="One interface and one subnet your router already routes (the router holds the gateway address, usually .1). Each function's address is added to the interface as a secondary address with this subnet's prefix."
        />
        <div className="grid gap-4 p-4 sm:grid-cols-3">
          <Field
            label="Interface"
            hint="The NIC or VLAN interface facing the router, the base stations and EasyIMS. It may be the management interface."
            error={err("interface")}
          >
            <Select value={pn.interface} onChange={(e) => setPN((l) => void (l.interface = e.target.value))}>
              <option value="">Choose an interface…</option>
              {ifaces.map((i) => (
                <option key={i.name} value={i.name}>
                  {i.name}
                  {i.addresses?.length ? ` (${i.addresses.join(", ")})` : " (no address)"}
                  {i.name === facts?.default_interface ? " · management" : ""}
                </option>
              ))}
            </Select>
          </Field>
          <Field
            label="Subnet"
            hint="The network with its prefix length, for example 10.10.51.0/24. The functions' addresses must sit inside it."
            error={err("subnet")}
          >
            <Input
              className="mono"
              value={pn.subnet}
              placeholder="10.10.51.0/24"
              onChange={(e) => setPN((l) => void (l.subnet = e.target.value.trim()))}
            />
          </Field>
          <Field
            label="First function address"
            hint={
              err("start")
                ? undefined
                : used.length
                  ? `Uses ${used.length} addresses: ${used[0]} to ${used[used.length - 1]} (${nfs.length} functions${pn.dns_address ? ", BIND" : ""}${pn.ntp_address ? ", the NTP service" : ""}). Pick a start that skips the router's and other hosts' addresses.`
                  : `Never assumed to be .1. ${nfs.length} functions, BIND and the NTP service take consecutive free addresses from here.`
            }
            error={err("start")}
          >
            <Input
              className="mono"
              value={pn.start}
              placeholder="10.10.51.30"
              onChange={(e) => setPN((l) => void (l.start = e.target.value.trim()))}
            />
          </Field>
        </div>
        {upf && site.dnns.length > 0 && (
          <div className="border-t border-line px-4 py-3 text-[12.5px] text-fg-muted">
            Your router needs this subnet as a connected network and, for the UE pools, static routes via the UPF:{" "}
            <span className="mono">
              {site.dnns.map((d) => `${d.subnet} via ${upf}`).join(", ")}
            </span>
            . There is no OSPF or BGP on this host in this layout.
          </div>
        )}
      </Card>

      <Card>
        <CardHeader
          title="Network function addresses"
          description="Each function listens on its own address, so the base stations, EasyIMS and the ePDG reach it directly. S1-U (SGW-U) and N3 (UPF) both use UDP 2152, which is why they differ."
          actions={
            <Button
              size="sm"
              variant="outline"
              disabled={!ready || alloc.isPending}
              loading={alloc.isPending}
              onClick={() => alloc.mutate({})}
              title="Hand out the addresses again from the start address"
            >
              <RefreshCw className="size-3.5" /> Re-assign
            </Button>
          }
        />
        <ErrorBox error={alloc.error} className="mx-4 mb-3" />
        {allocProblems.length > 0 && (
          <Callout tone="warn" className="mx-4 mb-3">
            <ul className="list-disc pl-5">
              {allocProblems.map((x, i) => (
                <li key={i}>{x.message}</li>
              ))}
            </ul>
          </Callout>
        )}
        {ready ? (
          <Table>
            <thead>
              <tr>
                <Th>Function</Th>
                <Th>Answers on</Th>
                <Th className="w-56">Address</Th>
              </tr>
            </thead>
            <tbody>
              {[...nfs, "dns", "ntp"].map((nf) => {
                const svc = nf in SERVICE_ROWS ? SERVICE_ROWS[nf as ServiceRow] : undefined;
                const ip = (svc ? pn[svc.field] : pn.nf_addresses?.[nf]) ?? "";
                const field = svc ? svc.field : `nf_addresses.${nf}`;
                const e = err(field);
                const w = fieldWarning(problems, `network.l2.per_nf.${field}`);
                const info = svc ? null : nfInfo(nf);
                return (
                  <tr key={nf}>
                    <Td>
                      <div className="flex items-center gap-1.5">
                        <span className="font-medium">{info ? info.title : svc!.title}</span>
                        <Help>{info ? `${info.name}: ${info.what}` : svc!.help}</Help>
                      </div>
                    </Td>
                    <Td>
                      <div className="flex flex-wrap gap-1">
                        {(svc ? [...svc.terms] : nfRoles(nf, site.core_type)).map((t) => (
                          <TermBadge key={t} term={t} />
                        ))}
                      </div>
                    </Td>
                    <Td>
                      <div className="flex items-center gap-1.5">
                        <Input
                          className={cn("mono h-7.5", (e || w) && "border-warn")}
                          value={ip}
                          placeholder={nf === "ntp" ? "none: no time served" : undefined}
                          aria-invalid={!!e || undefined}
                          aria-label={`${info ? info.title : svc!.title} address`}
                          onChange={(ev) =>
                            setPN((l) => {
                              if (svc) l[svc.field] = ev.target.value.trim();
                              else l.nf_addresses = { ...(l.nf_addresses ?? {}), [nf]: ev.target.value.trim() };
                            })
                          }
                        />
                        {nf === "ntp" && !ip && writable && (
                          <Button size="sm" variant="outline" disabled={!ready} loading={addNTP.isPending} onClick={() => addNTP.mutate()} title="Take the next free address after the others">
                            Add
                          </Button>
                        )}
                      </div>
                      {(e || w) && <p className={cn("mt-1 text-xs", e ? "text-err" : "text-warn")}>{e || w}</p>}
                    </Td>
                  </tr>
                );
              })}
            </tbody>
          </Table>
        ) : (
          <p className="px-4 pb-4 text-[12.5px] text-fg-muted">
            Enter the subnet and the first address and the functions' addresses fill in by themselves.
          </p>
        )}
        <div className="border-t border-line px-4 py-3 text-[12.5px] text-fg-muted">
          Each address is put on the interface at deploy. UE pools stay behind the UPF: give the router a static route for each.
          {alloc.isPending && <Spinner className="ml-2 inline size-3" />}
        </div>
      </Card>
    </div>
  );
}

function L2Form({ site, set, problems, facts }: StepProps) {
  const ran = neededRan(site.core_type);
  const clash = l2Clash(site);
  const l2err = fieldError(problems, "network.l2");
  return (
    <Card>
      <CardHeader
        title="RAN interfaces"
        description="Where each base-station interface listens. Pick an address this host already has, or add a new one: it is put on the interface when you deploy."
      />
      {l2err && <ErrorBox error={l2err} className="mx-4 mt-3" />}
      <div className="divide-y divide-line">
        {ran.map((r) => (
          <BindingRow
            key={r.key}
            r={r}
            b={site.network.l2?.[r.key] ?? { interface: "", address: "" }}
            onChange={(b) =>
              set((s) => {
                s.network.l2 = { ...(s.network.l2 ?? {}), [r.key]: b };
              })
            }
            facts={facts}
            others={ran
              .filter((o) => o.key !== r.key)
              .map((o) => site.network.l2?.[o.key]?.address ?? "")
              .filter(Boolean)}
            error={
              fieldError(problems, `network.l2.${r.key}.interface`) ??
              fieldError(problems, `network.l2.${r.key}.address`) ??
              (r.key === "n3" && clash ? clash : undefined)
            }
            warning={fieldWarning(problems, `network.l2.${r.key}.address`)}
          />
        ))}
      </div>
      {site.core_type === "both" && (
        <div className="border-t border-line px-4 py-3">
          <Callout tone="info" title="Why S1-U and N3 need different addresses">
            The SGW-U (4G user data) and the UPF (5G user data) both receive
            GTP-U tunnels on UDP port 2152, and only one program can listen on
            a given address and port. S1-MME and N2 may share an address with
            each other and with either, because they use different SCTP ports
            (36412 and 38412).
          </Callout>
        </div>
      )}
    </Card>
  );
}

function BindingRow({
  r,
  b,
  onChange,
  facts,
  others,
  error,
  warning,
}: {
  r: RanIf;
  b: Binding;
  onChange: (b: Binding) => void;
  facts?: HostFacts;
  others: string[];
  error?: string;
  warning?: string;
}) {
  const ifaces = (facts?.interfaces ?? []).filter((i) => i.name !== "lo" && !isCoreDummy(i.name) && i.name !== "ogstun");
  const onIface = hostAddresses(facts).filter((a) => a.iface === b.interface);
  const known = onIface.some((a) => a.cidr === b.address);
  const [adding, setAdding] = useState(!!b.address && !known);
  const isNew = adding || (!!b.address && !known);
  return (
    <div className="grid gap-3 px-4 py-3 md:grid-cols-[minmax(0,1.1fr)_minmax(0,1fr)_minmax(0,1.3fr)]">
      <div className="min-w-0">
        <div className="flex items-center gap-2">
          <TermBadge term={r.label.toLowerCase()} tone="accent" />
          <span className="text-[12px] text-fg-subtle">{r.proto} · {nfInfo(r.nf).title}</span>
        </div>
        <p className="mt-1 text-[12.5px] text-fg-muted">{r.what}</p>
      </div>
      <Field label="Interface">
        <Select
          className="w-full"
          value={b.interface}
          aria-invalid={!!error || undefined}
          onChange={(e) => {
            const name = e.target.value;
            const first = hostAddresses(facts).find((a) => a.iface === name);
            setAdding(!first);
            onChange({ interface: name, address: first?.cidr ?? "" });
          }}
        >
          <option value="">Choose an interface…</option>
          {ifaces.map((i) => (
            <option key={i.name} value={i.name}>
              {i.name}
              {i.up ? "" : " (down)"}
              {i.name === facts?.default_interface ? " · management" : ""}
            </option>
          ))}
        </Select>
      </Field>
      <div className="space-y-2">
        <Field label="Address" error={error} hint={warning}>
          <Select
            className="w-full"
            value={isNew ? NEW : b.address}
            disabled={!b.interface}
            aria-invalid={!!error || undefined}
            onChange={(e) => {
              if (e.target.value === NEW) {
                setAdding(true);
                onChange({ ...b, address: suggestAddress(facts, b.interface, others) });
              } else {
                setAdding(false);
                onChange({ ...b, address: e.target.value });
              }
            }}
          >
            {!b.address && !isNew && <option value="">Choose an address…</option>}
            {onIface.map((a) => (
              <option key={a.cidr} value={a.cidr}>
                {a.cidr}
              </option>
            ))}
            <option value={NEW}>Add a new address…</option>
          </Select>
        </Field>
        {isNew && (
          <Field
            label="New address (with prefix length)"
            hint="Added to the interface at deploy. Make sure no other device on that network uses it."
          >
            <Input
              className="mono"
              value={b.address}
              placeholder={suggestAddress(facts, b.interface, others) || "192.0.2.26/24"}
              onChange={(e) => onChange({ ...b, address: e.target.value.trim() })}
            />
          </Field>
        )}
      </div>
    </div>
  );
}

function L3Form({ site, set, problems, facts, writable }: StepProps) {
  const l3 = site.network.l3!;
  const err = (f: string) => fieldError(problems, `network.l3.${f}`);
  const nfs = enabledNFs(site.core_type);
  const setL3 = (fn: (l: L3) => void) => set((s) => fn(s.network.l3!));
  const ifaces = (facts?.interfaces ?? []).filter((i) => i.name !== "lo" && !isCoreDummy(i.name) && i.name !== "ogstun");
  const [allocProblems, setAllocProblems] = useState<Problem[]>([]);
  const alloc = useMutation({
    mutationFn: (keep: Record<string, string>) =>
      unwrap(
        api.POST("/core/allocate", {
          body: { block: l3.block, core_type: site.core_type as CoreType, keep, dns_address: l3.dns_address || undefined },
        }),
      ),
    onSuccess: (r) => {
      setAllocProblems(r.problems ?? []);
      setL3((l) => {
        l.nf_addresses = { ...r.addresses };
        l.dns_address = r.dns_address;
        l.ntp_address = r.ntp_address;
      });
    },
  });
  // Adds the NTP service /32 to a plan that has none (saved before the NTP
  // service existed): the next free address of the block after the others.
  const addNTP = useMutation({
    mutationFn: () =>
      unwrap(
        api.POST("/core/allocate", {
          body: { block: l3.block, core_type: site.core_type as CoreType, keep: l3.nf_addresses ?? {}, dns_address: l3.dns_address || undefined },
        }),
      ),
    onSuccess: (r) => setL3((l) => void (l.ntp_address = r.ntp_address)),
  });
  // Fill the table when the block (or the core type) changes and some
  // function has no address in it yet; addresses already in the block stay.
  const key = `${l3.block}|${site.core_type}`;
  const last = useRef<string>("");
  useEffect(() => {
    if (!writable || !parseCIDR(l3.block) || last.current === key) return;
    const inBlock = Object.fromEntries(
      Object.entries(l3.nf_addresses ?? {}).filter(([nf, ip]) => nfs.includes(nf) && inPrefix(ip, l3.block)),
    );
    if (nfs.every((nf) => inBlock[nf])) {
      last.current = key;
      return;
    }
    const t = setTimeout(() => {
      last.current = key;
      alloc.mutate(inBlock);
    }, 400);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, writable]);
  const size = blockSize(l3.block);

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader
          title="Transit link to your router"
          description="The link this host and your OSPF router share. OSPF learns the network functions' /32 addresses over it."
        />
        <div className="grid gap-4 p-4 sm:grid-cols-3">
          <Field
            label="Transit interface"
            hint={
              fieldWarning(problems, "network.l3.transit_interface") ??
              "The interface cabled to the router. A dedicated one is safer than the management interface."
            }
            error={err("transit_interface")}
          >
            <Select
              value={l3.transit_interface}
              onChange={(e) => setL3((l) => void (l.transit_interface = e.target.value))}
            >
              <option value="">Choose an interface…</option>
              {ifaces.map((i) => (
                <option key={i.name} value={i.name}>
                  {i.name}
                  {i.addresses?.length ? ` (${i.addresses.join(", ")})` : " (no address)"}
                  {i.name === facts?.default_interface ? " · management" : ""}
                </option>
              ))}
            </Select>
          </Field>
          <Field
            label="Transit address"
            hint="This host's address on the link, with prefix length. It is also the OSPF router ID."
            error={err("transit_address")}
          >
            <Input
              className="mono"
              value={l3.transit_address}
              placeholder="203.0.113.225/24"
              onChange={(e) => setL3((l) => void (l.transit_address = e.target.value.trim()))}
            />
          </Field>
          <Field
            label="OSPF area"
            hint="The area the link and the /32s join; 0.0.0.0 is the backbone and the usual choice."
            error={err("area")}
          >
            <Input
              className="mono"
              value={l3.area}
              onChange={(e) => setL3((l) => void (l.area = e.target.value.trim()))}
            />
          </Field>
        </div>
      </Card>

      <Card>
        <CardHeader
          title="Network function addresses"
          description="Each function gets one /32 from the service block, on its own dummy interface (dummy-<name>), and listens only there. Your router learns them over OSPF."
          actions={
            <Button
              size="sm"
              variant="outline"
              disabled={!parseCIDR(l3.block) || alloc.isPending}
              loading={alloc.isPending}
              onClick={() => alloc.mutate({})}
              title="Hand out the addresses again from the start of the block"
            >
              <RefreshCw className="size-3.5" /> Re-assign
            </Button>
          }
        />
        <div className="grid gap-4 p-4 sm:grid-cols-3">
          <Field
            label="Service block"
            hint={
              size
                ? `${size} usable addresses; this core type needs ${nfs.length + 2} (${nfs.length} functions, BIND and the NTP service).`
                : `A prefix routed to nothing else yet; ${nfs.length} functions, BIND and the NTP service need at least a /27.`
            }
            error={err("block")}
          >
            <Input
              className="mono"
              value={l3.block}
              placeholder="198.51.100.96/27"
              onChange={(e) => setL3((l) => void (l.block = e.target.value.trim()))}
            />
          </Field>
        </div>
        <ErrorBox error={alloc.error} className="mx-4 mb-3" />
        {allocProblems.length > 0 && (
          <Callout tone="warn" className="mx-4 mb-3">
            <ul className="list-disc pl-5">
              {allocProblems.map((x, i) => (
                <li key={i}>{x.message}</li>
              ))}
            </ul>
          </Callout>
        )}
        {parseCIDR(l3.block) ? (
          <Table>
            <thead>
              <tr>
                <Th>Function</Th>
                <Th>Answers on</Th>
                <Th className="w-56">Address (/32)</Th>
              </tr>
            </thead>
            <tbody>
              {nfs.map((nf) => {
                const ip = l3.nf_addresses?.[nf] ?? "";
                const e = err(`nf_addresses.${nf}`);
                const w = fieldWarning(problems, `network.l3.nf_addresses.${nf}`) ??
                  (ip && parseIPv4(ip) !== null && !inPrefix(ip, l3.block) ? "Outside the service block." : undefined);
                const info = nfInfo(nf);
                return (
                  <tr key={nf}>
                    <Td>
                      <div className="flex items-center gap-1.5">
                        <span className="font-medium">{info.title}</span>
                        <Help>
                          {info.name}: {info.what}
                        </Help>
                      </div>
                    </Td>
                    <Td>
                      <div className="flex flex-wrap gap-1">
                        {nfRoles(nf, site.core_type).map((t) => (
                          <TermBadge key={t} term={t} />
                        ))}
                      </div>
                    </Td>
                    <Td>
                      <Input
                        className={cn("mono h-7.5", (e || w) && "border-warn")}
                        value={ip}
                        aria-invalid={!!e || undefined}
                        aria-label={`${info.title} address`}
                        onChange={(ev) =>
                          setL3((l) => void (l.nf_addresses = { ...(l.nf_addresses ?? {}), [nf]: ev.target.value.trim() }))
                        }
                      />
                      {(e || w) && <p className={cn("mt-1 text-xs", e ? "text-err" : "text-warn")}>{e || w}</p>}
                    </Td>
                  </tr>
                );
              })}
              {(["dns", "ntp"] as const).map((k) => {
                const svc = SERVICE_ROWS[k];
                const ip = l3[svc.field] ?? "";
                const e = err(svc.field);
                const w = fieldWarning(problems, `network.l3.${svc.field}`) ??
                  (ip && parseIPv4(ip) !== null && !inPrefix(ip, l3.block) ? "Outside the service block." : undefined);
                return (
                  <tr key={k}>
                    <Td>
                      <div className="flex items-center gap-1.5">
                        <span className="font-medium">{svc.title}</span>
                        <Help>{svc.help} Its /32 is on dummy-{k} and advertised like the functions&apos;.</Help>
                      </div>
                    </Td>
                    <Td>
                      <div className="flex flex-wrap gap-1">
                        {svc.terms.map((t) => (
                          <TermBadge key={t} term={t} />
                        ))}
                      </div>
                    </Td>
                    <Td>
                      <div className="flex items-center gap-1.5">
                        <Input
                          className={cn("mono h-7.5", (e || w) && "border-warn")}
                          value={ip}
                          placeholder={k === "dns" ? "assigned when saved" : "none: no time served"}
                          aria-invalid={!!e || undefined}
                          aria-label={`${svc.title} address`}
                          onChange={(ev) => setL3((l) => void (l[svc.field] = ev.target.value.trim()))}
                        />
                        {k === "ntp" && !ip && writable && (
                          <Button size="sm" variant="outline" disabled={!parseCIDR(l3.block)} loading={addNTP.isPending} onClick={() => addNTP.mutate()} title="Take the next free /32 of the block after the others">
                            Add
                          </Button>
                        )}
                      </div>
                      {(e || w) && <p className={cn("mt-1 text-xs", e ? "text-err" : "text-warn")}>{e || w}</p>}
                    </Td>
                  </tr>
                );
              })}
            </tbody>
          </Table>
        ) : (
          <p className="px-4 pb-4 text-[12.5px] text-fg-muted">
            Enter the service block and the addresses fill in by themselves.
          </p>
        )}
        <div className="border-t border-line px-4 py-3 text-[12.5px] text-fg-muted">
          OSPF advertises exactly these /32s and the transit subnet, never a
          UE pool. The UE pools go to EasyIMS over BGP only (the EasyIMS
          step); the NATed ones (internet) leave through this host&apos;s own
          address, so your router needs no routes back to those phones.
          {alloc.isPending && <Spinner className="ml-2 inline size-3" />}
        </div>
      </Card>

      <Section
        title="Advanced: OSPF details"
        description="Defaults suit FRR, Cisco and MikroTik routers. Match these to the router's side of the link."
      >
        <div className="grid gap-4 p-4 sm:grid-cols-3">
          <Field
            label="OSPF priority"
            hint="0 means this host never becomes the designated router (DR) on the link, so your router stays in charge. Keep 0."
            error={err("ospf_priority")}
          >
            <NumberInput value={l3.ospf_priority} min={0} max={255} onChange={(v) => setL3((l) => void (l.ospf_priority = v))} />
          </Field>
          <Field
            label="Hello interval (s)"
            hint="Seconds between OSPF hello packets. Must equal the router's (usually 10)."
            error={err("hello")}
          >
            <NumberInput value={l3.hello} min={1} max={65535} onChange={(v) => setL3((l) => void (l.hello = v))} />
          </Field>
          <Field
            label="Dead interval (s)"
            hint="Seconds without hellos before the neighbour counts as down. Must equal the router's (usually 40)."
            error={err("dead")}
          >
            <NumberInput value={l3.dead} min={2} max={65535} onChange={(v) => setL3((l) => void (l.dead = v))} />
          </Field>
          <Field
            label="Authentication"
            hint="MD5 signs every OSPF packet with a shared key; the router must use the same key. None is fine on a private link."
            error={err("auth")}
          >
            <Select value={l3.auth || "none"} onChange={(e) => setL3((l) => void (l.auth = e.target.value))}>
              <option value="none">None</option>
              <option value="md5">MD5 (message digest)</option>
            </Select>
          </Field>
          {l3.auth === "md5" && (
            <Field label="MD5 key" hint="1 to 16 characters, no spaces. Key ID 1." error={err("auth_key")}>
              <Input
                className="mono"
                value={l3.auth_key ?? ""}
                maxLength={16}
                onChange={(e) => setL3((l) => void (l.auth_key = e.target.value))}
              />
            </Field>
          )}
          <Field
            label="Ignore MTU mismatch"
            hint="Form the adjacency even if the two ends' MTUs differ. Turn on only if the neighbour stays stuck in ExStart."
          >
            <div className="flex h-8.5 items-center">
              <Switch
                checked={l3.mtu_ignore}
                label="Ignore MTU mismatch"
                onCheckedChange={(v) => setL3((l) => void (l.mtu_ignore = v))}
              />
            </div>
          </Field>
        </div>
      </Section>
    </div>
  );
}

/* ---------- 3. Data networks ---------- */

export function DnnStep({ site, set, problems, facts }: StepProps) {
  const err = (f: string) => fieldError(problems, f);
  const warn = (f: string) => fieldWarning(problems, f);
  const hasIms = site.dnns.some((d) => d.name === "ims");
  const ifaces = (facts?.interfaces ?? []).filter((i) => i.name !== "lo" && !isCoreDummy(i.name) && i.name !== "ogstun");
  return (
    <div className="space-y-4">
      <ErrorBox error={err("dnns")} />
      {site.dnns.map((d, i) => {
        const f = `dnns[${i}]`;
        const isIms = d.name === "ims";
        const locked = d.name === "internet" && site.dnns.filter((x) => x.name === "internet").length === 1;
        return (
          <Card key={i}>
            <CardHeader
              title={
                <span className="flex items-center gap-2">
                  <Globe className="size-4 text-accent" />
                  {d.name || "New data network"}
                  {isIms && <Badge tone="info">voice over IMS</Badge>}
                </span>
              }
              description={
                isIms
                  ? "The IMS data network carries SIP and voice to an IMS core such as EasyIMS. Phones open it next to the internet one."
                  : "A data network (DNN in 5G, APN in 4G) is what a phone asks for to get a data session and an address."
              }
              actions={
                !locked && (
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => set((s) => void s.dnns.splice(i, 1))}
                  >
                    <Trash2 className="size-3.5" /> Remove
                  </Button>
                )
              }
            />
            <div className="grid gap-4 p-4 sm:grid-cols-3">
              <Field
                label="Name"
                hint="What phones request (the APN setting); subscribers list it too."
                error={err(`${f}.name`)}
              >
                <Input
                  className="mono"
                  value={d.name}
                  disabled={locked}
                  onChange={(e) => set((s) => void (s.dnns[i].name = e.target.value.trim()))}
                />
              </Field>
              <Field
                label="UE address pool"
                hint={
                  blockSize(d.subnet)
                    ? `Addresses phones get here, as a prefix: room for ${blockSize(d.subnet) - 1} phones.`
                    : "Addresses phones get here, as a prefix such as 10.45.0.0/16."
                }
                error={err(`${f}.subnet`)}
              >
                <Input
                  className="mono"
                  value={d.subnet}
                  placeholder="10.45.0.0/16"
                  onChange={(e) =>
                    set((s) => {
                      const old = s.dnns[i];
                      const gwWasDefault = !old.gateway || old.gateway === firstHost(old.subnet);
                      old.subnet = e.target.value.trim();
                      if (gwWasDefault) old.gateway = firstHost(old.subnet);
                    })
                  }
                />
              </Field>
              <Field
                label="Gateway"
                hint="The core's own address in the pool, on the ogstun interface. Empty = the first address."
                error={err(`${f}.gateway`)}
              >
                <Input
                  className="mono"
                  value={d.gateway}
                  placeholder={firstHost(d.subnet)}
                  onChange={(e) => set((s) => void (s.dnns[i].gateway = e.target.value.trim()))}
                />
              </Field>
              <Field
                label="DNS servers"
                hint={warn(`${f}.dns`) ?? "Handed to phones, comma-separated."}
                error={err(`${f}.dns`) ?? (problems ?? []).find((p) => p.field.startsWith(`${f}.dns[`))?.message}
              >
                <ListInput
                  value={d.dns ?? []}
                  onChange={(v) => set((s) => void (s.dnns[i].dns = v))}
                  placeholder="8.8.8.8, 1.1.1.1"
                />
              </Field>
              <Field
                label="MTU"
                hint={warn(`${f}.mtu`) ?? "Largest packet phones send; 1400 leaves room for the GTP-U tunnel headers."}
                error={err(`${f}.mtu`)}
              >
                <NumberInput value={d.mtu} min={576} max={9000} onChange={(v) => set((s) => void (s.dnns[i].mtu = v))} />
              </Field>
              <Field
                label="NAT to the internet"
                hint="Hide the pool behind this host's address, so the internet answers without routes back to the phones."
              >
                <div className="flex h-8.5 items-center">
                  <Switch
                    checked={d.nat}
                    label="NAT"
                    onCheckedChange={(v) => set((s) => void (s.dnns[i].nat = v))}
                  />
                </div>
              </Field>
              <Field
                label="Announce over BGP"
                hint={
                  warn(`${f}.announce`) ??
                  "Announce the pool to the BGP neighbors (EasyIMS), so they reach the phones by their own addresses. Never into OSPF."
                }
              >
                <div className="flex h-8.5 items-center">
                  <Switch
                    checked={d.announce}
                    label="Announce over BGP"
                    onCheckedChange={(v) => set((s) => void (s.dnns[i].announce = v))}
                  />
                </div>
              </Field>
              {isIms && (
                <Field
                  label="P-CSCF addresses"
                  hint={
                    warn(`${f}.pcscf`) ??
                    "The IMS core's SIP entry point (the P-CSCF), handed to phones so they can register for voice. Comma-separated."
                  }
                  error={err(`${f}.pcscf`) ?? (problems ?? []).find((p) => p.field.startsWith(`${f}.pcscf[`))?.message}
                >
                  <ListInput
                    value={d.pcscf ?? []}
                    onChange={(v) => set((s) => void (s.dnns[i].pcscf = v))}
                    placeholder={(site.ims?.pcscf ?? []).join(", ") || "192.0.2.10"}
                  />
                </Field>
              )}
            </div>
          </Card>
        );
      })}
      <div className="flex flex-wrap gap-2">
        <Button variant="outline" size="sm" onClick={() => set((s) => void s.dnns.push(newDNN(s.dnns)))}>
          <Plus className="size-3.5" /> Add data network
        </Button>
        <Button
          variant="outline"
          size="sm"
          disabled={hasIms}
          title={hasIms ? "There is an IMS data network already" : undefined}
          onClick={() => set((s) => void s.dnns.push(imsDNN(s.dnns)))}
        >
          <Plus className="size-3.5" /> Add IMS data network
        </Button>
      </div>

      <Card>
        <CardHeader
          title="Internet access"
          description="Where the phones' traffic leaves this host. Pools with NAT on are masqueraded behind this interface's address."
        />
        <div className="grid gap-4 p-4 sm:grid-cols-2">
          <Field
            label="NAT interface"
            hint="Normally the interface with the default route."
            error={err("network.nat_interface")}
          >
            <Select
              value={site.network.nat_interface}
              onChange={(e) => set((s) => void (s.network.nat_interface = e.target.value))}
            >
              <option value="">
                Default route{facts?.default_interface ? ` (${facts.default_interface})` : ""}
              </option>
              {ifaces.map((i) => (
                <option key={i.name} value={i.name}>
                  {i.name}
                  {i.addresses?.length ? ` (${i.addresses.map(cidrIP).join(", ")})` : ""}
                </option>
              ))}
            </Select>
          </Field>
        </div>
      </Card>

      <CoreDnsCard site={site} set={set} problems={problems} />

      <SpeedTestCard site={site} set={set} problems={problems} />

      <IPerfCard site={site} set={set} problems={problems} />

      <UpfCard site={site} set={set} problems={problems} facts={facts} />

      {has4G(site.core_type) && <SgwuCard site={site} set={set} problems={problems} facts={facts} />}
    </div>
  );
}

/** The address BIND answers phones on: its /32 in L3, the IMS-facing address in L2 (with EasyIMS on). */
function dnsAddress(site: Site): string {
  if (site.network.mode === "l3") return site.network.l3?.dns_address ?? "";
  return site.ims?.enabled ? cidrIP(site.network.l2?.ims_facing?.address ?? "") : "";
}

function CoreDnsCard({ site, set, problems }: Pick<StepProps, "site" | "set" | "problems">) {
  const err = (f: string) => fieldError(problems, f);
  const warn = (f: string) => fieldWarning(problems, f);
  const x = dnsAddress(site);
  const auto = x ? site.dnns.filter((d) => (d.dns ?? []).includes(x)).map((d) => `${d.name} (${d.subnet})`) : [];
  const records: DNSRecord[] = site.dns?.records ?? [];
  const setDns = (fn: (d: NonNullable<Site["dns"]>) => void) =>
    set((s) => {
      s.dns = { clients: [], records: [], ...s.dns };
      fn(s.dns);
    });
  return (
    <Card>
      <CardHeader
        title="Core DNS"
        description="What BIND answers for phones and other networks, beyond the core's own names: resolving any name for Wi-Fi networks and the pools that use it, and local records."
      />
      <div className="space-y-4 p-4">
        <Field
          label="DNS clients"
          hint={
            warn("dns.clients") ??
            `Networks (CIDR) or addresses that may ask BIND${x ? ` on ${x}` : ""} and have it resolve any name: Wi-Fi networks that hand out only this DNS address, a management network. ${
              auto.length
                ? `Added automatically, because they hand out ${x}: ${auto.join(", ")}.`
                : x
                  ? `Data networks that hand out ${x} as a DNS server are added automatically.`
                  : "BIND has no address to answer on yet (L3 mode, or an IMS-facing address with the EasyIMS settings on)."
            }`
          }
          error={err("dns.clients") ?? (problems ?? []).find((p) => p.field.startsWith("dns.clients["))?.message}
        >
          <ListInput
            value={site.dns?.clients ?? []}
            onChange={(v) => setDns((d) => void (d.clients = v))}
            placeholder="198.51.100.0/24, 203.0.113.0/26"
          />
        </Field>
        <div>
          <div className="mb-1 text-sm font-medium">Local DNS records</div>
          <p className="mb-2 text-xs text-fg-subtle">
            Names the core's DNS answers itself (A records), such as a carrier's Wi-Fi calling name that must point at the ePDG. A name
            inside one of the core's zones joins it; any other name gets a small zone of its own. Other types (AAAA, CNAME, SRV, NAPTR,
            TXT, MX, PTR) and overrides of the core's own names are on the DNS page's Records tab.
          </p>
          {records.some((r) => (r.type && r.type !== "A") || r.override) && (
            <p className="mb-2 text-xs text-fg-muted">
              Also In The Plan: {records.filter((r) => (r.type && r.type !== "A") || r.override).length} record(s) edited on the DNS page.
            </p>
          )}
          <div className="space-y-2">
            {records.map((r, i) => {
              if ((r.type && r.type !== "A") || r.override) return null;
              const e = err(`dns.records[${i}].name`) ?? err(`dns.records[${i}].address`);
              return (
                <div key={i}>
                  <div className="flex items-center gap-2">
                    <Input
                      className="mono w-72"
                      aria-label="Record name"
                      value={r.name}
                      placeholder="wo.example.net"
                      onChange={(ev) => setDns((d) => void (d.records![i].name = ev.target.value.trim().toLowerCase()))}
                    />
                    <Input
                      className="mono w-44"
                      aria-label="Record address"
                      value={r.address}
                      placeholder="192.0.2.60"
                      onChange={(ev) => setDns((d) => void (d.records![i].address = ev.target.value.trim()))}
                    />
                    <Button
                      size="icon"
                      variant="ghost"
                      aria-label="Remove record"
                      onClick={() => setDns((d) => void d.records!.splice(i, 1))}
                    >
                      <Trash2 className="size-4" />
                    </Button>
                  </div>
                  {e && <p className="mt-1 text-xs text-err">{e}</p>}
                </div>
              );
            })}
          </div>
          <Button
            size="sm"
            variant="outline"
            className="mt-2"
            onClick={() => setDns((d) => void (d.records = [...(d.records ?? []), { name: "", address: "" }]))}
          >
            <Plus className="size-3.5" /> Add record
          </Button>
        </div>
      </div>
    </Card>
  );
}

const speedDefaults: SpeedTest = { disabled: false, dnns: [], port: 80 };

/** The speed test: a LibreSpeed page on the UE pools' gateway addresses, for phones to measure their path through the core. */
function SpeedTestCard({ site, set, problems }: Pick<StepProps, "site" | "set" | "problems">) {
  const err = (f: string) => fieldError(problems, f);
  const warn = (f: string) => fieldWarning(problems, f);
  const st = { ...speedDefaults, ...site.speedtest };
  const setSt = (fn: (x: SpeedTest) => void) =>
    set((s) => {
      const x = { ...speedDefaults, ...s.speedtest };
      fn(x);
      s.speedtest = x;
    });
    const urls = speedTestURLs(site, st).map((u) => u.url);
  const named = st.dnns ?? [];
  return (
    <Card>
      <CardHeader
        title={
          <span className="flex items-center gap-2">
            <Gauge className="size-4 text-accent" />
            Speed test
            {!st.disabled && <Badge tone="info">on</Badge>}
          </span>
        }
        description="A LibreSpeed page served on the data networks' gateway addresses (on ogstun): a phone opens it in its browser and measures download, upload, ping and jitter through the radio, the UPF and the core. Every finished test is saved on the Speed tests page, with the UE that ran it. The test duration, streams and other page parameters are on that page, Server tab (same plan, same draft)."
      />
      <div className="grid gap-4 p-4 sm:grid-cols-3">
        <Field
          label="Speed test"
          hint="On by default, also for plans saved before this existed. On: the core runs the speed-test service and the firewall opens its port to the UE pools only (never to the management network). Turn it off to stop and remove it at the next deployment."
        >
          <div className="flex h-8.5 items-center">
            <Switch checked={!st.disabled} label="Speed test" onCheckedChange={(v) => setSt((x) => void (x.disabled = !v))} />
          </div>
        </Field>
        <Field
          label="Port"
          hint={warn("speedtest.port") ?? "TCP port, 1-65535. 0 or empty: 80, so phones need type no port. The page is reachable from the UE pools only."}
          error={err("speedtest.port")}
        >
          <NumberInput value={st.port} min={0} max={65535} onChange={(v) => setSt((x) => void (x.port = v))} />
        </Field>
        <Field
          label="Address phones open"
          hint={
            !st.disabled
              ? "Type this in the phone's browser (plain http, no certificate). It is the gateway of each chosen data network, so the phone must have a session on that network."
              : "Shown once the speed test is on: the gateway address of each chosen data network."
          }
        >
          <div className="mono flex min-h-8.5 flex-col justify-center text-sm">{!st.disabled ? urls.filter(Boolean).map((u) => <span key={u}>{u}</span>) : <span className="text-fg-subtle">off</span>}</div>
        </Field>
        <div className="sm:col-span-3">
          <Field
            label="Data networks"
            hint={
              warn("speedtest.dnns") ??
              "Which data networks' gateway addresses serve the page. None selected: the first data network that is not for IMS or XCAP (the internet one). A phone reaches only the gateway of the network its session is on."
            }
            error={err("speedtest.dnns") ?? (problems ?? []).find((p) => p.field.startsWith("speedtest.dnns["))?.message}
          >
            <div className="flex flex-wrap gap-x-6 gap-y-2">
              {site.dnns.map((d) => (
                <div key={d.name} className="flex items-center gap-2 text-sm">
                  <Switch
                    checked={named.some((n) => n.toLowerCase() === d.name.toLowerCase())}
                    label={`Serve on ${d.name}`}
                    onCheckedChange={(v) =>
                      setSt((x) => {
                        const rest = (x.dnns ?? []).filter((n) => n.toLowerCase() !== d.name.toLowerCase());
                        x.dnns = v ? [...rest, d.name] : rest;
                      })
                    }
                  />
                  <span>
                    {d.name} <span className="mono text-fg-subtle">{d.gateway || (d.subnet ? firstHost(d.subnet) : "")}</span>
                  </span>
                </div>
              ))}
            </div>
          </Field>
        </div>
      </div>
    </Card>
  );
}

const MIB = 1048576;
const bufferPresets = [0, 1, 2, 4, 8, 16].map((m) => m * MIB);

/** "4 MiB", "512 KiB" or "1000 B": a buffer size as an operator reads it. */
function bufferLabel(bytes: number): string {
  if (bytes === 0) return "Kernel default";
  if (bytes % MIB === 0) return `${bytes / MIB} MiB`;
  if (bytes % 1024 === 0) return `${bytes / 1024} KiB`;
  return `${bytes} B`;
}

/** One GTP-U socket buffer size: presets, plus the plan's own value when it is none of them. */
function BufferSelect({ label, value, onChange, error }: { label: string; value: number; onChange: (v: number) => void; error?: string }) {
  const options = bufferPresets.includes(value) ? bufferPresets : [...bufferPresets, value].sort((a, b) => a - b);
  return (
    <Field
      label={label}
      hint="Applies to every GTP-U socket; Linux reserves twice the size. A size above the host's limit also raises net.core.rmem_max / wmem_max."
      error={error}
    >
      <Select value={String(value)} onChange={(e) => onChange(Number(e.target.value))}>
        {options.map((b) => (
          <option key={b} value={b}>
            {bufferLabel(b)}
            {b === 0 ? " (0)" : ""}
          </option>
        ))}
      </Select>
    </Field>
  );
}

const upfDefaults: UPF = {
  backend: "socket",
  workers: 0,
  cpu_affinity: [],
  n6_steering: "fixed",
  receive_batch: 0,
  transmit_batch: 0,
  receive_buffer: 0,
  transmit_buffer: 0,
};

/** The UPF's data plane: the socket backend, or EasyCore-gOpen5GS's native one (worker threads on a multi-queue TUN). */
function UpfCard({ site, set, problems, facts }: Pick<StepProps, "site" | "set" | "problems" | "facts">) {
  const err = (f: string) => fieldError(problems, f);
  const warn = (f: string) => fieldWarning(problems, f);
  const upf = { ...upfDefaults, ...site.upf };
  const native = upf.backend === "native";
  const cpus = facts?.cpus ?? 0;
  // The SGW-U's pinned workers (4G traffic crosses both functions).
  const otherCpus = has4G(site.core_type as CoreType) && site.sgwu?.backend === "native" ? (site.sgwu.cpu_affinity ?? []) : [];
  const needsHelp = cpuListNeedsHelp(upf.cpu_affinity, cpus, otherCpus);
  const showSuggest = !!(err("upf.cpu_affinity") || warn("upf.cpu_affinity")) || (upf.cpu_affinity ?? []).length > 0 && needsHelp;
  const setUpf = (fn: (u: UPF) => void) =>
    set((s) => {
      const u = { ...upfDefaults, ...s.upf };
      fn(u);
      s.upf = u;
    });
  return (
    <Card>
      <CardHeader
        title={
          <span className="flex items-center gap-2">
            <Cpu className="size-4 text-accent" />
            UPF data plane
            {native && <Badge tone="info">native</Badge>}
          </span>
        }
        description="How the UPF moves the phones' packets between the radios (GTP-U) and the data networks (ogstun)."
      />
      <div className="grid gap-4 p-4 sm:grid-cols-3">
        <Field
          label="Backend"
          hint="Socket: one thread does all the forwarding. Native: worker threads, each with its own queue on a multi-queue ogstun, for more throughput. Switching restarts the UPF and recreates ogstun."
          error={err("upf.backend")}
        >
          <Select
            value={upf.backend || "socket"}
            onChange={(e) => {
              const backend = e.target.value as UPF["backend"];
              setUpf((u) => void (u.backend = backend));
              if (backend === "native" && needsHelp) {
                fetchCpuSuggestion(otherCpus, "upf")
                  .then((r) => setUpf((u) => void ((u.workers = r.workers), (u.cpu_affinity = r.cpu_affinity ?? []))))
                  .catch(() => undefined);
              }
            }}
          >
            <option value="socket">Socket (default)</option>
            <option value="native">Native (multithreaded)</option>
          </Select>
        </Field>
        {!native && <p className="text-[12.5px] text-fg-muted sm:col-span-2">{socketNote("UPF")}</p>}
        {native && (
          <>
            <Field
              label="Workers"
              hint={warn("upf.workers") ?? "Forwarding threads, 1-32. 0: one per CPU in the list below, else up to four."}
              error={err("upf.workers")}
            >
              <NumberInput value={upf.workers} min={0} max={32} onChange={(v) => setUpf((u) => void (u.workers = v))} />
            </Field>
            <Field
              label="Worker CPUs"
              hint={
                warn("upf.cpu_affinity") ??
                `One CPU number per worker; each worker runs only there. Empty: the workers run on any CPU.${cpus ? ` This host has ${cpus} CPUs (0-${cpus - 1}).` : ""}`
              }
              error={err("upf.cpu_affinity")}
            >
              <ListInput
                value={(upf.cpu_affinity ?? []).map(String)}
                onChange={(v) =>
                  setUpf(
                    (u) =>
                      void (u.cpu_affinity = v
                        .map((x) => x.trim())
                        .filter((x) => x !== "")
                        .map((x) => (/^\d+$/.test(x) ? Number(x) : NaN))
                        .filter((n) => !Number.isNaN(n))),
                  )
                }
                placeholder={cpus >= 8 ? "4, 5, 6, 7" : "2, 3"}
              />
              {showSuggest && (
                <SuggestCpus
                  avoid={otherCpus}
                  nf="upf"
                  reason={whySuggest(upf.cpu_affinity, cpus, otherCpus)}
                  onPick={(w, c) => setUpf((u) => void ((u.workers = w), (u.cpu_affinity = c)))}
                />
              )}
            </Field>
            <Field
              label="N6 steering"
              hint={warn("upf.n6_steering") ?? "Fixed keeps each downlink flow on one worker. Kernel uses Linux's own spread (for diagnostics; it can reorder a flow)."}
              error={err("upf.n6_steering")}
            >
              <Select value={upf.n6_steering || "fixed"} onChange={(e) => setUpf((u) => void (u.n6_steering = e.target.value as UPF["n6_steering"]))}>
                <option value="fixed">Fixed (default)</option>
                <option value="kernel">Kernel</option>
              </Select>
            </Field>
            <Field label="Receive batch" hint="Packets read per call, 1-32. 0: 16." error={err("upf.receive_batch")}>
              <NumberInput value={upf.receive_batch} min={0} max={32} onChange={(v) => setUpf((u) => void (u.receive_batch = v))} />
            </Field>
            <Field label="Transmit batch" hint="Packets sent per call, 1-32. 0: 16." error={err("upf.transmit_batch")}>
              <NumberInput value={upf.transmit_batch} min={0} max={32} onChange={(v) => setUpf((u) => void (u.transmit_batch = v))} />
            </Field>
          </>
        )}
        <BufferSelect label="GTP-U receive buffer" value={upf.receive_buffer ?? 0} error={err("upf.receive_buffer")} onChange={(n) => setUpf((x) => void (x.receive_buffer = n))} />
        <BufferSelect label="GTP-U send buffer" value={upf.transmit_buffer ?? 0} error={err("upf.transmit_buffer")} onChange={(n) => setUpf((x) => void (x.transmit_buffer = n))} />
      </div>
    </Card>
  );
}


/** Asks the server for a worker count and CPU list that avoids the other function's CPUs. */
function fetchCpuSuggestion(avoid: number[], nf: "upf" | "sgwu"): Promise<CpuSuggestion> {
  return unwrap(api.GET("/core/cpu-suggestion", { params: { query: { avoid: avoidQuery(avoid), nf } } }));
}

/** The "Use suggested CPUs" action under a worker CPU list. */
function SuggestCpus({ reason, avoid, nf, onPick }: { reason: string; avoid: number[]; nf: "upf" | "sgwu"; onPick: (workers: number, cpus: number[]) => void }) {
  const ask = useMutation({
    mutationFn: () => fetchCpuSuggestion(avoid, nf),
    onSuccess: (r) => onPick(r.workers, r.cpu_affinity ?? []),
  });
  return (
    <div className="mt-1.5 flex flex-wrap items-center gap-2 text-[12px] text-fg-muted">
      <Button size="sm" variant="secondary" loading={ask.isPending} onClick={() => ask.mutate()}>
        Use suggested CPUs
      </Button>
      {reason && <span>{reason}</span>}
      {ask.isError && <span className="text-err">The suggestion could not be loaded.</span>}
    </div>
  );
}

const sgwuDefaults: SGWU = {
  backend: "socket",
  workers: 0,
  cpu_affinity: [],
  receive_batch: 0,
  transmit_batch: 0,
  receive_buffer: 0,
  transmit_buffer: 0,
};

/** The SGW-U's data plane (4G): the socket backend, or EasyCore-gOpen5GS's native relay workers. */
function SgwuCard({ site, set, problems, facts }: Pick<StepProps, "site" | "set" | "problems" | "facts">) {
  const err = (f: string) => fieldError(problems, f);
  const warn = (f: string) => fieldWarning(problems, f);
  const sgwu = { ...sgwuDefaults, ...site.sgwu };
  const native = sgwu.backend === "native";
  const cpus = facts?.cpus ?? 0;
  // The UPF's pinned workers (4G traffic crosses both functions).
  const otherCpus = site.upf?.backend === "native" ? (site.upf.cpu_affinity ?? []) : [];
  const needsHelp = cpuListNeedsHelp(sgwu.cpu_affinity, cpus, otherCpus);
  const showSuggest = !!(err("sgwu.cpu_affinity") || warn("sgwu.cpu_affinity")) || (sgwu.cpu_affinity ?? []).length > 0 && needsHelp;
  const setSgwu = (fn: (g: SGWU) => void) =>
    set((s) => {
      const g = { ...sgwuDefaults, ...s.sgwu };
      fn(g);
      s.sgwu = g;
    });
  return (
    <Card>
      <CardHeader
        title={
          <span className="flex items-center gap-2">
            <Cpu className="size-4 text-accent" />
            SGW-U data plane
            {native && <Badge tone="info">native</Badge>}
          </span>
        }
        description="How the SGW-U relays 4G user data between the eNodeBs (S1-U) and the UPF (S5/S8-U). Every LTE packet crosses it before the UPF."
      />
      <div className="grid gap-4 p-4 sm:grid-cols-3">
        <Field
          label="Backend"
          hint="Socket: one thread relays every packet. Native: relay worker threads on the SGW-U's own address, for more LTE throughput; idle phones, End Markers and handover forwarding stay on the SGW-U's thread. Switching restarts the SGW-U: 4G data stops for those seconds."
          error={err("sgwu.backend")}
        >
          <Select
            value={sgwu.backend || "socket"}
            onChange={(e) => {
              const backend = e.target.value as SGWU["backend"];
              setSgwu((g) => void (g.backend = backend));
              // Native needs CPUs of its own: fill them in when the list is empty or can't work.
              if (backend === "native" && needsHelp) {
                fetchCpuSuggestion(otherCpus, "sgwu")
                  .then((r) => setSgwu((g) => void ((g.workers = r.workers), (g.cpu_affinity = r.cpu_affinity ?? []))))
                  .catch(() => undefined);
              }
            }}
          >
            <option value="socket">Socket (default)</option>
            <option value="native">Native (multithreaded)</option>
          </Select>
        </Field>
        {!native && <p className="text-[12.5px] text-fg-muted sm:col-span-2">{socketNote("SGW-U")}</p>}
        {native && (
          <>
            <Field
              label="Workers"
              hint={warn("sgwu.workers") ?? "Relay threads, 1-32. 0: one per CPU in the list below, else up to four. One or two carry an LTE cell."}
              error={err("sgwu.workers")}
            >
              <NumberInput value={sgwu.workers} min={0} max={32} onChange={(v) => setSgwu((g) => void (g.workers = v))} />
            </Field>
            <Field
              label="Worker CPUs"
              hint={
                warn("sgwu.cpu_affinity") ??
                `One CPU number per worker; each worker runs only there. Keep them off the UPF's worker CPUs. Empty: the workers run on any CPU.${cpus ? ` This host has ${cpus} CPUs (0-${cpus - 1}).` : ""}`
              }
              error={err("sgwu.cpu_affinity")}
            >
              <ListInput
                value={(sgwu.cpu_affinity ?? []).map(String)}
                onChange={(v) =>
                  setSgwu(
                    (g) =>
                      void (g.cpu_affinity = v
                        .map((x) => x.trim())
                        .filter((x) => x !== "")
                        .map((x) => (/^\d+$/.test(x) ? Number(x) : NaN))
                        .filter((n) => !Number.isNaN(n))),
                  )
                }
                placeholder="2, 3"
              />
              {showSuggest && (
                <SuggestCpus
                  avoid={otherCpus}
                  nf="sgwu"
                  reason={whySuggest(sgwu.cpu_affinity, cpus, otherCpus)}
                  onPick={(w, c) => setSgwu((g) => void ((g.workers = w), (g.cpu_affinity = c)))}
                />
              )}
            </Field>
            <Field label="Receive batch" hint="Packets read per call, 1-32. 0: 16." error={err("sgwu.receive_batch")}>
              <NumberInput value={sgwu.receive_batch} min={0} max={32} onChange={(v) => setSgwu((g) => void (g.receive_batch = v))} />
            </Field>
            <Field label="Transmit batch" hint="Packets sent per call, 1-32. 0: 16." error={err("sgwu.transmit_batch")}>
              <NumberInput value={sgwu.transmit_batch} min={0} max={32} onChange={(v) => setSgwu((g) => void (g.transmit_batch = v))} />
            </Field>
          </>
        )}
        <BufferSelect label="GTP-U receive buffer" value={sgwu.receive_buffer ?? 0} error={err("sgwu.receive_buffer")} onChange={(n) => setSgwu((x) => void (x.receive_buffer = n))} />
        <BufferSelect label="GTP-U send buffer" value={sgwu.transmit_buffer ?? 0} error={err("sgwu.transmit_buffer")} onChange={(n) => setSgwu((x) => void (x.transmit_buffer = n))} />
      </div>
    </Card>
  );
}
