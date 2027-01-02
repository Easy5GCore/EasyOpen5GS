// System > CPU & NUMA: this host's sockets, NUMA nodes, physical cores and
// logical CPUs as a grid (GET /system/cpu), the NICs on their nodes, per-CPU
// utilisation as a heat colour, NIC queue IRQs as markers, and chips for the
// UPF's workers, the SGW-U's relays and the control plane.
//
// The UPF's and SGW-U's chips sit where the core draft pins them
// (upf/sgwu cpu_affinity): drag one onto a CPU (or select it and pick a
// CPU, or use Move to CPU) to change the draft; add and remove workers here
// and the workers count follows. Save and Review & deploy go through the
// core plan like the UPF and SGW-U cards of Core setup. Control-plane pinning
// and IRQ affinity are shown only.
//
// Drag and drop uses native pointer events (mouse, touch and pen alike, no
// library): a few handlers and document.elementFromPoint find the CPU under
// the pointer. The pure parts are in lib/cpumap.ts.
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useMutation } from "@tanstack/react-query";
import { toast } from "sonner";
import { Cpu, LayoutGrid, Play, Plus, Save, Trash2, Undo2, X } from "lucide-react";
import { api, unwrap, type CoreSite } from "@/lib/api";
import { useLiveQuery } from "@/lib/live";
import { has4G } from "@/lib/core";
import { cn, fmtBytes } from "@/lib/utils";
import {
  FN_LABEL,
  HEAT_LEGEND,
  WORKER_NOUN,
  checkPlacement,
  controlByCpu,
  cpuFacts,
  cpuLabel,
  dropOnto,
  fmtList,
  gridTemplate,
  heatLevel,
  irqsByCpu,
  liveWorkers,
  livePlan,
  nicNodesFor,
  perfChanged,
  pinnedCpu,
  removeWorker,
  slots,
  applyLayout,
  type CpuMap,
  type CpuNIC,
  type CpuThread,
  type Density,
  type Finding,
  type Fn,
  type FnPlan,
  type GridNode,
  type Source,
} from "@/lib/cpumap";
import { Badge, Button, Callout, Card, CardHeader, Confirm, Dot, ErrorBox, PageActionBar, Select, Spinner, Table, Td, Th } from "@/components/ui";
import { DeployStep, ReviewStep } from "@/components/core/CoreDeploy";
import { useCoreDraft } from "@/components/core/useCoreDraft";
import { SystemTabStack } from "@/components/system/SystemTabStack";

type Stage = "edit" | "review" | "deploy";

const FN_CHIP: Record<Fn, string> = {
  upf: "bg-accent text-accent-fg",
  sgwu: "bg-violet text-surface",
};
const FN_OUTLINE: Record<Fn, string> = {
  upf: "border-accent text-accent",
  sgwu: "border-violet text-violet",
};
const HEAT_BG = [
  "",
  "bg-[color-mix(in_oklab,var(--warn)_10%,var(--surface))]",
  "bg-[color-mix(in_oklab,var(--warn)_22%,var(--surface))]",
  "bg-[color-mix(in_oklab,var(--warn)_38%,var(--surface))]",
  "bg-[color-mix(in_oklab,var(--err)_40%,var(--surface))]",
] as const;
const HATCH = "bg-[repeating-linear-gradient(135deg,transparent_0_5px,color-mix(in_oklab,var(--fg-subtle)_22%,transparent)_5px_6px)]";

const upfDefaults: FnPlan = { backend: "socket", workers: 0, cpu_affinity: [] };

/** The draft's UPF / SGW-U data-plane fields. */
function planOf(site: CoreSite | null | undefined, fn: Fn): FnPlan | undefined {
  if (!site) return undefined;
  if (fn === "sgwu" && !has4G(site.core_type)) return undefined;
  const p = fn === "upf" ? site.upf : site.sgwu;
  return { ...upfDefaults, ...p, cpu_affinity: p?.cpu_affinity ?? [] };
}

/**
 * coreGrid lets the roomy and compact cells fill the node's width: as many
 * core columns as fit at the cell's smallest width per thread, stretched,
 * but no wider than its largest, so a small host doesn't get giant cells.
 * Dense cells keep one small size and wrap.
 */
function coreGrid(d: Density, threads: number, cores: number): React.CSSProperties | undefined {
  if (d === "dense" || threads < 1) return undefined;
  const [lo, hi] = d === "roomy" ? [5.5, 9.5] : [3.6, 5.5];
  const min = threads * lo + (threads > 1 ? 0.5 : 0);
  return { gridTemplateColumns: `repeat(auto-fit, minmax(${min}rem, 1fr))`, maxWidth: `${cores * threads * hi}rem` };
}

function workerName(fn: Fn, i: number | "new") {
  return i === "new" ? `a new ${FN_LABEL[fn]} ${WORKER_NOUN[fn]}` : `${FN_LABEL[fn]} ${WORKER_NOUN[fn]} ${i}`;
}

/** CpuNumaTab is System > CPU & NUMA. */
export function CpuNumaTab() {
  const c = useCoreDraft();
  const q = useLiveQuery({
    topic: "status:cpu", queryKey: ["system-cpu"],
    queryFn: () => unwrap(api.GET("/system/cpu")),
  });
  const [stage, setStage] = useState<Stage>("edit");
  const [toReview, setToReview] = useState(false);
  if (!q.data) return q.error ? <ErrorBox error={q.error} /> : <Spinner />;
  const m = q.data;
  const site = c.work;
  const state = c.st.data;
  const review = async () => {
    setToReview(true);
    const ok = await c.saveNow();
    setToReview(false);
    if (ok) setStage("review");
  };
  const restarts = (["upf", "sgwu"] as Fn[]).filter((fn) => perfChanged(planOf(site, fn), state?.applied ? planOf(state.applied, fn) : undefined)).map((fn) => FN_LABEL[fn]);

  return (
    <>
      {stage === "edit" && (
        <SystemTabStack>
          <HostCard m={m} />
          <MapCard m={m} c={c} />
          <InterfacesCard m={m} />
          <ThreadsCard m={m} />
        </SystemTabStack>
      )}
      {stage === "review" && (
        <SystemTabStack>
          <Callout tone="warn" title="Deploying restarts the data plane">
            {restarts.length > 0 ? (
              <>
                Deploying writes the <span className="mono">performance:</span> block of{" "}
                {restarts.map((r) => (r === "UPF" ? "upf.yaml" : "sgwu.yaml")).join(" and ")} and restarts the {restarts.join(" and the ")}:{" "}
                {restarts.includes("SGW-U") && !restarts.includes("UPF") ? "4G data stops" : "the phones' data stops"} for a few seconds, then the workers
                start on their new CPUs. Phones stay attached.
              </>
            ) : (
              <>The UPF's and SGW-U's workers and CPUs are as in force: no data-plane function restarts for them.</>
            )}{" "}
            If the draft also holds changes made elsewhere in the core plan, the list below shows them: they are deployed too. A file you edited by hand
            is merged or asked about, never silently overwritten.
          </Callout>
          <ReviewStep
            canDeploy={c.writable && c.missing.length === 0}
            deploying={c.deploy.isPending}
            onDeploy={(ack, overwrite) => c.deploy.mutate({ ack, overwrite }, { onSuccess: () => setStage("deploy") })}
            error={c.deploy.error}
            goStep={() => setStage("edit")}
            deployed={!!state?.deployed}
          />
        </SystemTabStack>
      )}
      {stage === "deploy" && <DeployStep jobId={c.jobId} onBack={() => setStage("edit")} />}

      {state && (
        <PageActionBar>
          {state.deployed ? <Badge tone="ok">deployed</Badge> : <Badge>not deployed</Badge>}
          {!c.writable && <Badge>read-only</Badge>}
          {c.dirty && (
            <Badge tone="warn">
              <Dot tone="warn" /> unsaved changes
            </Badge>
          )}
          {stage !== "edit" && (
            <Button variant="ghost" size="sm" onClick={() => setStage("edit")}>
              Back to the map
            </Button>
          )}
          {c.writable && c.dirty && (
            <Button variant="ghost" size="sm" onClick={c.discard} disabled={c.save.isPending}>
              <Undo2 className="size-3.5" /> Discard
            </Button>
          )}
          {c.writable && (
            <Button
              variant="outline"
              size="sm"
              disabled={!c.unsaved}
              loading={c.save.isPending && !toReview}
              onClick={() => c.save.mutate(c.work!, { onSuccess: () => toast.success("Draft saved. Deploy to make it live.") })}
            >
              <Save className="size-3.5" /> Save draft
            </Button>
          )}
          {c.writable && (
            <Button variant="primary" size="sm" disabled={c.deploy.isPending || stage === "review"} loading={toReview} onClick={() => void review()}>
              <Play className="size-3.5" /> Review & deploy
            </Button>
          )}
        </PageActionBar>
      )}
      <Confirm
        open={c.blocker.status === "blocked"}
        onOpenChange={(v) => !v && c.blocker.reset?.()}
        title="Leave without saving?"
        confirmLabel="Discard changes"
        danger
        onConfirm={() => c.blocker.proceed?.()}
      >
        Your changes to the UPF's and SGW-U's workers are not saved and will be lost.
      </Confirm>
    </>
  );
}

/* ---------- This host ---------- */

function HostCard({ m }: { m: CpuMap }) {
  const t = m.topology;
  const g = gridTemplate(m);
  const v = m.virtualization;
  const facts: [string, ReactNode][] = [
    ["Logical CPUs", `${t.online.length} online${t.offline.length ? ` · ${t.offline.length} offline (${fmtList(t.offline)})` : ""}`],
    ["Sockets", String(t.sockets.length)],
    ["NUMA nodes", t.nodes.map((n) => `node ${n.id}: CPUs ${fmtList(n.cpus) || "none"}${n.mem_total ? `, ${fmtBytes(n.mem_total)}` : ""}`).join(" · ")],
    [
      "Physical cores",
      `${t.sockets.reduce((a, s) => a + s.nodes.reduce((b, n) => b + n.cores.length, 0), 0)} · ${
        g.threadsPerCore > 1 ? `${g.threadsPerCore} threads per core (SMT)` : "one thread per core (no SMT)"
      }`,
    ],
    ["Isolated CPUs", t.isolated.length ? <span className="mono">{fmtList(t.isolated)}</span> : "none"],
    ["Kept for the control plane", <span className="mono">{fmtList(m.reserved_cpus) || "—"}</span>],
    ["Machine", v.vm ? `virtual machine${v.kind ? ` (${v.kind})` : ""}${v.product ? ` · ${v.product}` : ""}` : `bare metal${v.product ? ` · ${v.product}` : ""}`],
  ];
  return (
    <Card>
      <CardHeader
        title={
          <span className="flex items-center gap-2">
            <Cpu className="size-4 text-accent" /> Processors
          </span>
        }
        description="Read from this host's /sys and /proc: sockets, NUMA nodes, physical cores and the logical CPUs the kernel numbers."
      />
      {v.vm && (
        <Callout tone="info" title="A virtual machine: this is the topology the hypervisor presents" className="mx-4 mt-3">
          EasyOpen5GS sees the vCPUs, sockets and NUMA nodes the hypervisor gives this VM, not the host's own. Pinning a worker to a vCPU only helps when the
          hypervisor keeps that vCPU on one host core: set the VM's CPU pinning, NUMA layout and NIC placement on the hypervisor. EasyOpen5GS never calls a
          hypervisor.
        </Callout>
      )}
      {m.problems.length > 0 && (
        <Callout tone="warn" title="Not everything could be read" className="mx-4 mt-3">
          <ul className="list-disc pl-4">
            {m.problems.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        </Callout>
      )}
      <dl className="divide-y divide-line/70">
        {facts.map(([k, val]) => (
          <div key={k} className="grid grid-cols-[minmax(0,11rem)_1fr] gap-3 px-4 py-2 text-[13px]">
            <dt className="text-fg-muted">{k}</dt>
            <dd className="min-w-0 break-words">{val}</dd>
          </div>
        ))}
      </dl>
    </Card>
  );
}

/* ---------- The map ---------- */

type Draft = ReturnType<typeof useCoreDraft>;

interface DragState {
  src: Source;
  x: number;
  y: number;
  over: number | null;
}

function MapCard({ m, c }: { m: CpuMap; c: Draft }) {
  const g = useMemo(() => gridTemplate(m), [m]);
  const facts = useMemo(() => cpuFacts(m), [m]);
  const site = c.work;
  // Without the core plan (no config.read), the workers as they run now.
  const plans: Record<Fn, FnPlan | undefined> = site
    ? { upf: planOf(site, "upf"), sgwu: planOf(site, "sgwu") }
    : { upf: livePlan(m.threads, "upf"), sgwu: livePlan(m.threads, "sgwu") };
  const editable = (fn: Fn) => !!site && c.writable && plans[fn]?.backend === "native";
  const usage = useMemo(() => new Map(m.usage.map((u) => [u.cpu, u.busy])), [m.usage]);
  const irqs = useMemo(() => irqsByCpu(m.nics), [m.nics]);
  const control = useMemo(() => controlByCpu(m.threads), [m.threads]);
  const live: Record<Fn, Map<number, CpuThread>> = { upf: liveWorkers(m.threads, "upf"), sgwu: liveWorkers(m.threads, "sgwu") };
  const mains = m.threads.filter((t) => t.role === "upf-main" || t.role === "sgwu-main");
  const reserved = useMemo(() => new Set(m.reserved_cpus), [m.reserved_cpus]);
  const findings = checkPlacement({
    upf: plans.upf,
    sgwu: plans.sgwu,
    cpuCount: g.cpuCount,
    facts,
    reserved: m.reserved_cpus,
    controlPinned: m.control_pinned,
    nicNodes: nicNodesFor(m),
    multiNode: g.nodeCount > 1,
  });
  const flagged = new Map<number, "error" | "warning">();
  for (const f of findings) for (const cpu of f.cpus) if (flagged.get(cpu) !== "error") flagged.set(cpu, f.severity);

  const [sel, setSel] = useState<Source | null>(null);
  const [drag, setDrag] = useState<DragState | null>(null);
  const [said, setSaid] = useState("");

  const setPlan = useCallback(
    (fn: Fn, p: FnPlan) =>
      c.set((s) => {
        const cur = fn === "upf" ? s.upf : s.sgwu;
        const next = { ...cur, ...p } as typeof cur;
        if (fn === "upf") s.upf = next as CoreSite["upf"];
        else s.sgwu = next as CoreSite["sgwu"];
      }),
    [c],
  );

  const place = (src: Source, cpu: number) => {
    const p = plans[src.fn];
    if (!p || !editable(src.fn)) return;
    if (!facts.online.has(cpu)) {
      setSaid(`CPU ${cpu} is offline: nothing changed.`);
      return;
    }
    const n = dropOnto(p, src, cpu);
    if (!n) {
      setSaid(`${workerName(src.fn, src.worker)} stays where it is.`);
      return;
    }
    setPlan(src.fn, n);
    setSel(null);
    setSaid(src.worker === "new" ? `Added ${FN_LABEL[src.fn]} ${WORKER_NOUN[src.fn]} on CPU ${cpu}.` : `${workerName(src.fn, src.worker)} moved to CPU ${cpu}.`);
  };
  const remove = (src: Source) => {
    const p = plans[src.fn];
    if (!p || src.worker === "new") return;
    const n = removeWorker(p, src.worker);
    if (!n) {
      setSaid(`The ${FN_LABEL[src.fn]} keeps at least one ${WORKER_NOUN[src.fn]}: switch it to the socket backend in Core setup instead.`);
      return;
    }
    setPlan(src.fn, n);
    setSel(null);
    setSaid(`${workerName(src.fn, src.worker)} removed; the ${FN_LABEL[src.fn]} now has ${Math.max(n.workers, (n.cpu_affinity ?? []).length)} ${WORKER_NOUN[src.fn]}s.`);
  };

  // Escape cancels a selection or a drag.
  useEffect(() => {
    if (!sel && !drag) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setSel(null);
        setDrag(null);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [sel, drag]);

  // Pointer drag: a chip starts it after a few pixels of movement; the CPU
  // under the pointer (data-cpu) is the target; a click without movement
  // selects the chip instead.
  const start = useRef<{ src: Source; x: number; y: number; id: number } | null>(null);
  // A drag may end in a click on the chip: that click must not select it.
  // (The chip can be re-created in its new cell, so no click may come: a
  // time window, not a flag that would swallow the next real click.)
  const droppedAt = useRef(0);
  const cpuAt = (x: number, y: number): number | null => {
    const el = document.elementFromPoint(x, y)?.closest<HTMLElement>("[data-cpu]");
    return el ? Number(el.dataset.cpu) : null;
  };
  const chipPointer = (src: Source) => ({
    onPointerDown: (e: React.PointerEvent<HTMLElement>) => {
      if (e.button !== 0 || !editable(src.fn)) return;
      start.current = { src, x: e.clientX, y: e.clientY, id: e.pointerId };
      e.currentTarget.setPointerCapture(e.pointerId);
    },
    onPointerMove: (e: React.PointerEvent<HTMLElement>) => {
      const s = start.current;
      if (!s || s.id !== e.pointerId) return;
      if (!drag && Math.hypot(e.clientX - s.x, e.clientY - s.y) < 5) return;
      setDrag({ src: s.src, x: e.clientX, y: e.clientY, over: cpuAt(e.clientX, e.clientY) });
    },
    onPointerUp: (e: React.PointerEvent<HTMLElement>) => {
      const s = start.current;
      start.current = null;
      if (!s || s.id !== e.pointerId) return;
      if (drag) {
        const cpu = cpuAt(e.clientX, e.clientY);
        droppedAt.current = performance.now();
        setDrag(null);
        if (cpu !== null) place(s.src, cpu);
        e.preventDefault();
      }
    },
    onPointerCancel: () => {
      start.current = null;
      setDrag(null);
    },
  });
  const clickChip = (src: Source) => {
    if (performance.now() - droppedAt.current < 400) return;
    if (drag || !editable(src.fn)) return;
    setSel((cur) => (cur && cur.fn === src.fn && cur.worker === src.worker ? null : src));
  };

  const suggest = useMutation({
    mutationFn: () => {
      const want = (fn: Fn) => {
        const s = slots(plans[fn]);
        return s.auto ? 0 : Math.max(plans[fn]?.workers ?? 0, s.cpus.length);
      };
      return unwrap(api.GET("/core/cpu-suggestion", { params: { query: { upf_workers: want("upf"), sgwu_workers: want("sgwu") } } }));
    },
    onSuccess: (r) => {
      const done: string[] = [];
      for (const fn of ["upf", "sgwu"] as Fn[]) {
        const p = plans[fn];
        const l = fn === "upf" ? r.layout.upf : r.layout.sgwu;
        if (!p || !editable(fn) || l.workers === 0) continue;
        setPlan(fn, applyLayout(p, l.workers, l.cpu_affinity));
        done.push(`${FN_LABEL[fn]} on ${fmtList(l.cpu_affinity)}`);
      }
      setSel(null);
      setSaid(done.length ? `Suggested layout: ${done.join(", ")}. Save the draft, then Review & deploy.` : "No native UPF or SGW-U to place, or no free core.");
      if (done.length) toast.success(`Suggested layout applied to the draft: ${done.join(", ")}`);
      else toast.info("Nothing to place: the suggestion found no free core, or no function uses the native backend.");
    },
  });

  const anyNative = editable("upf") || editable("sgwu");
  const big = g.density !== "roomy";

  // Everything that sits on a CPU, for the cells.
  const chipsOn = new Map<number, ReactNode[]>();
  const labelsOn = new Map<number, string[]>();
  const put = (cpu: number, node: ReactNode, label: string) => {
    chipsOn.set(cpu, [...(chipsOn.get(cpu) ?? []), node]);
    labelsOn.set(cpu, [...(labelsOn.get(cpu) ?? []), label]);
  };
  const unpinned: Source[] = [];
  for (const fn of ["upf", "sgwu"] as Fn[]) {
    const p = plans[fn];
    if (!p) continue;
    if (p.backend !== "native") continue;
    const s = slots(p);
    s.cpus.forEach((cpu, i) => {
      const l = live[fn].get(i);
      const deployed = pinnedCpu(l) === cpu;
      const src: Source = { fn, worker: i };
      put(
        cpu,
        <WorkerChip
          key={`${fn}-${i}`}
          src={src}
          density={g.density}
          pending={!deployed}
          selected={!!sel && sel.fn === fn && sel.worker === i}
          dragging={!!drag && drag.src.fn === fn && drag.src.worker === i}
          editable={editable(fn)}
          onClick={() => clickChip(src)}
          pointer={chipPointer(src)}
          liveCpu={pinnedCpu(l)}
        />,
        `${workerName(fn, i)}${deployed ? "" : " (not deployed yet)"}`,
      );
      // Where it runs now, when the draft moves it.
      const at = pinnedCpu(l);
      if (!deployed && at >= 0)
        put(at, <GhostChip key={`${fn}-${i}-live`} fn={fn} worker={i} density={g.density} to={cpu} />, `${workerName(fn, i)} runs here until the next deployment`);
    });
    for (let i = s.cpus.length; i < s.cpus.length + s.unpinned; i++) unpinned.push({ fn, worker: i });
  }
  for (const t of mains)
    if (t.last_cpu >= 0) {
      const fn: Fn = t.role === "upf-main" ? "upf" : "sgwu";
      put(
        t.last_cpu,
        <span
          key={`main-${t.tid}`}
          title={`${FN_LABEL[fn]} main thread (${t.name}, may run on ${fmtList(t.allowed)}): signalling, timers and the bearers that stay off the workers`}
          className={cn("inline-flex items-center rounded border px-1 font-medium leading-4", FN_OUTLINE[fn], big ? "text-[9px]" : "text-[10px]")}
        >
          {big ? (fn === "upf" ? "U" : "S") : FN_LABEL[fn]}
          <span className="opacity-70">·m</span>
        </span>,
        `${FN_LABEL[fn]} main thread last ran here`,
      );
    }
  for (const [cpu, ts] of control) {
    const cp = ts.filter((t) => t.role === "control");
    const db = ts.filter((t) => t.role === "database");
    if (cp.length)
      put(
        cpu,
        <span
          key="cp"
          title={`Control plane last ran here: ${cp.map((t) => t.nf.toUpperCase()).join(", ")}`}
          className={cn("inline-flex items-center rounded border border-line-strong bg-surface-3 px-1 leading-4 text-fg-muted", big ? "text-[9px]" : "text-[10px]")}
        >
          CP{cp.length > 1 ? ` ${cp.length}` : ""}
        </span>,
        `control plane: ${cp.map((t) => t.nf.toUpperCase()).join(", ")}`,
      );
    if (db.length)
      put(
        cpu,
        <span
          key="db"
          title="MongoDB (the subscriber database) last ran here"
          className={cn("inline-flex items-center rounded border border-line-strong bg-surface-3 px-1 leading-4 text-fg-muted", big ? "text-[9px]" : "text-[10px]")}
        >
          DB
        </span>,
        "MongoDB",
      );
  }

  const cell = (cpu: number) => {
    const busy = usage.get(cpu);
    const lv = heatLevel(busy);
    const q = irqs.get(cpu) ?? [];
    const flag = flagged.get(cpu);
    const over = drag?.over === cpu;
    const iso = facts.isolated.has(cpu);
    const res = reserved.has(cpu);
    const extra = [...(labelsOn.get(cpu) ?? [])];
    if (res) extra.push("kept for the control plane");
    if (q.length) extra.push(`queue IRQs: ${q.map((x) => `${x.name} (${x.irq})`).join(", ")}`);
    if (flag) extra.push(flag === "error" ? "has an error" : "has a warning");
    const label = cpuLabel(cpu, facts, busy, extra);
    const target = !!sel || !!drag;
    return (
      <div
        key={cpu}
        data-cpu={cpu}
        role="button"
        tabIndex={target ? 0 : -1}
        aria-label={label}
        title={label}
        onClick={() => sel && place(sel, cpu)}
        onKeyDown={(e) => {
          if (sel && (e.key === "Enter" || e.key === " ")) {
            e.preventDefault();
            place(sel, cpu);
          }
        }}
        className={cn(
          "relative flex flex-col rounded-[5px] border text-left transition-colors",
          g.density === "roomy" && "min-h-[4.25rem] w-full min-w-[5.5rem] p-1",
          g.density === "compact" && "min-h-[3rem] w-full min-w-[3.6rem] p-0.5",
          g.density === "dense" && "min-h-8 w-8 p-px",
          HEAT_BG[lv] || "bg-surface",
          res && HATCH,
          flag === "error" ? "border-err" : flag === "warning" ? "border-warn" : "border-line",
          target && "cursor-pointer hover:border-accent focus-visible:outline-2 focus-visible:outline-accent",
          over && "outline-2 outline-offset-1 outline-accent",
        )}
      >
        <div className="flex items-start justify-between gap-0.5">
          <span className={cn("mono leading-none text-fg", g.density === "dense" ? "text-[8.5px]" : g.density === "compact" ? "text-[10px]" : "text-[11px] font-medium")}>
            {cpu}
          </span>
          <span className="flex items-center gap-px" aria-hidden>
            {iso && g.density !== "dense" && <span className="rounded bg-info-soft px-0.5 text-[8.5px] leading-3 text-info">iso</span>}
            {q.slice(0, g.density === "dense" ? 2 : 4).map((x) => (
              <span key={x.irq} className="h-2 w-[3px] rounded-[1px] bg-info" />
            ))}
            {q.length > (g.density === "dense" ? 2 : 4) && g.density !== "dense" && <span className="text-[8px] leading-none text-info">+{q.length - 4}</span>}
          </span>
        </div>
        {g.density === "roomy" && (
          <span className="mono mt-0.5 text-[10px] leading-none text-fg-muted">{busy === undefined ? "" : `${Math.round(busy)} %`}</span>
        )}
        <div className={cn("mt-auto flex flex-wrap", g.density === "dense" ? "gap-px" : "gap-0.5 pt-0.5")}>{chipsOn.get(cpu)}</div>
        {g.density !== "dense" && busy !== undefined && (
          <span className="absolute inset-x-0.5 bottom-0 h-[2px] overflow-hidden rounded-full" aria-hidden>
            <span className={cn("block h-full", lv >= 4 ? "bg-err" : "bg-warn")} style={{ width: `${Math.min(100, busy)}%` }} />
          </span>
        )}
      </div>
    );
  };

  const nodeBox = (n: GridNode, multi: boolean) => (
    <div key={`${n.socket}-${n.node}`} className="min-w-0 rounded-lg border border-line bg-surface-2/60 p-2.5">
      <div className="mb-2 flex flex-wrap items-center gap-x-2 gap-y-1">
        <span className="text-[12.5px] font-semibold text-fg">{multi ? `NUMA node ${n.node}` : "All CPUs"}</span>
        <span className="text-[11.5px] text-fg-muted">
          {n.cores.length} core{n.cores.length === 1 ? "" : "s"} · CPUs <span className="mono">{fmtList(n.cpus)}</span>
          {n.memTotal > 0 && ` · ${fmtBytes(n.memTotal)}, ${fmtBytes(n.memFree)} free`}
        </span>
        <span className="flex flex-wrap gap-1">
          {n.nics.map((x) => (
            <NicBadge key={x.name} n={x} />
          ))}
        </span>
      </div>
      <div
        className={cn(g.density === "dense" ? "flex flex-wrap gap-1" : "grid gap-1.5")}
        style={coreGrid(g.density, g.threadsPerCore, n.cores.length)}
      >
        {n.cores.map((core) =>
          core.cpus.length > 1 ? (
            <div
              key={core.key}
              className={cn("gap-0.5 rounded-md border border-dashed border-line-strong p-0.5", g.density === "dense" ? "flex" : "grid auto-cols-fr grid-flow-col")}
              title={`Physical core ${core.coreId}: CPUs ${core.cpus.join(" and ")} are its SMT threads`}
            >
              {core.cpus.map(cell)}
            </div>
          ) : (
            cell(core.cpus[0])
          ),
        )}
      </div>
    </div>
  );

  const selName = sel ? workerName(sel.fn, sel.worker) : "";
  const selCpu = sel && sel.worker !== "new" ? (plans[sel.fn]?.cpu_affinity ?? [])[sel.worker] : undefined;
  return (
    <Card>
      <CardHeader
        title="CPU map"
        description="Sockets, then NUMA nodes, then physical cores (SMT threads side by side in a dashed box), then logical CPUs. Each NIC sits on its NUMA node. Drag a UPF worker or SGW-U relay onto a CPU to pin it there in the core draft."
        actions={
          c.writable && anyNative ? (
            <Button size="sm" variant="secondary" loading={suggest.isPending} onClick={() => suggest.mutate()}>
              <LayoutGrid className="size-3.5" /> Use suggested layout
            </Button>
          ) : undefined
        }
      />
      <div className="space-y-3 p-4">
        <Legend density={g.density} />
        {site && !anyNative && (
          <Callout tone="info">
            {c.writable
              ? "The UPF and SGW-U use the socket backend (one thread each), so there are no workers to place. Choose Native in Core setup, Data networks (UPF and SGW-U data plane cards) to pin workers here."
              : "You can view the map; changing the workers needs the config.write permission."}
          </Callout>
        )}
        {!site && c.st.error && <Callout tone="info">The core plan can't be read with your permissions: the workers are shown where they run now.</Callout>}
        {c.writable && anyNative && (
          <div className="flex flex-wrap items-center gap-2 text-[12.5px] text-fg-muted">
            <span>Add:</span>
            {(["upf", "sgwu"] as Fn[])
              .filter(editable)
              .map((fn) => {
                const src: Source = { fn, worker: "new" };
                const on = !!sel && sel.fn === fn && sel.worker === "new";
                return (
                  <button
                    key={fn}
                    type="button"
                    aria-pressed={on}
                    {...chipPointer(src)}
                    onClick={() => clickChip(src)}
                    className={cn(
                      "inline-flex touch-none items-center gap-1 rounded-md border border-dashed px-2 py-0.5 text-[12px] font-medium select-none",
                      FN_OUTLINE[fn],
                      on && "ring-2 ring-fg ring-offset-1 ring-offset-surface",
                    )}
                    title={`Drag onto a CPU, or select and pick a CPU, to add a ${FN_LABEL[fn]} ${WORKER_NOUN[fn]}`}
                  >
                    <Plus className="size-3" /> {FN_LABEL[fn]} {WORKER_NOUN[fn]}
                  </button>
                );
              })}
            {unpinned.length > 0 && (
              <>
                <span className="ml-2">Not pinned yet:</span>
                {unpinned.map((src) => (
                  <WorkerChip
                    key={`${src.fn}-u${src.worker}`}
                    src={src}
                    density="roomy"
                    pending
                    selected={!!sel && sel.fn === src.fn && sel.worker === src.worker}
                    dragging={!!drag && drag.src.fn === src.fn && drag.src.worker === src.worker}
                    editable={editable(src.fn)}
                    onClick={() => clickChip(src)}
                    pointer={chipPointer(src)}
                    liveCpu={-1}
                  />
                ))}
              </>
            )}
          </div>
        )}
        {sel && (
          <div className="flex flex-wrap items-center gap-2 rounded-md border border-accent/40 bg-accent-soft px-3 py-2 text-[12.5px]" role="group" aria-label="Selected worker">
            <span className="font-medium text-fg">
              {selName}
              {selCpu !== undefined ? ` (CPU ${selCpu})` : ""} selected.
            </span>
            <span className="text-fg-muted">Click a CPU on the map (or Tab to it and press Enter), or:</span>
            <label className="flex items-center gap-1.5">
              <span className="sr-only">Move to CPU</span>
              <Select
                className="h-7 w-auto py-0 text-[12.5px]"
                value=""
                onChange={(e) => e.target.value !== "" && place(sel, Number(e.target.value))}
              >
                <option value="">{sel.worker === "new" ? "Add on CPU…" : "Move to CPU…"}</option>
                {m.topology.online.map((cpu) => (
                  <option key={cpu} value={cpu}>
                    CPU {cpu}
                    {g.nodeCount > 1 ? ` · node ${facts.node.get(cpu)}` : ""}
                    {reserved.has(cpu) ? " · control plane" : ""}
                    {(usage.get(cpu) ?? 0) >= 5 ? ` · ${Math.round(usage.get(cpu)!)} %` : ""}
                  </option>
                ))}
              </Select>
            </label>
            {sel.worker !== "new" && (
              <Button size="sm" variant="ghost" onClick={() => remove(sel)}>
                <Trash2 className="size-3.5" /> Remove {WORKER_NOUN[sel.fn]}
              </Button>
            )}
            <Button size="sm" variant="ghost" onClick={() => setSel(null)}>
              <X className="size-3.5" /> Cancel
            </Button>
          </div>
        )}
        <p className="sr-only" aria-live="polite">
          {said}
        </p>
        {findings.length > 0 && <Findings findings={findings} />}
        {g.unplacedNics.length > 0 && (
          <div className="flex flex-wrap items-center gap-1.5 text-[12px] text-fg-muted">
            <span>NUMA node unknown:</span>
            {g.unplacedNics.map((x) => (
              <NicBadge key={x.name} n={x} />
            ))}
          </div>
        )}
        <div className="@container space-y-3">
          {g.sockets.map((s) => (
            <section key={s.id} aria-label={`Socket ${s.id}`} className={cn(g.sockets.length > 1 && "rounded-lg border border-line p-2.5")}>
              {g.sockets.length > 1 && (
                <h4 className="mb-2 text-[12.5px] font-semibold text-fg">
                  Socket {s.id} <span className="font-normal text-fg-muted">· {s.nodes.length} NUMA node{s.nodes.length === 1 ? "" : "s"}</span>
                </h4>
              )}
              <div className={cn("grid gap-2.5", s.nodes.length > 1 && "@3xl:grid-cols-2 @7xl:grid-cols-4")}>
                {s.nodes.map((n) => nodeBox(n, g.nodeCount > 1))}
              </div>
            </section>
          ))}
          {g.offline.length > 0 && (
            <div className="flex flex-wrap items-center gap-1.5 text-[12px] text-fg-muted">
              <span>Offline CPUs:</span>
              {g.offline.map((cpu) => (
                <span key={cpu} className="mono rounded border border-dashed border-line px-1.5 py-0.5 text-fg-subtle" title={`CPU ${cpu} is offline: no thread runs on it`}>
                  {cpu}
                </span>
              ))}
            </div>
          )}
        </div>
        <UserPlaneTable plans={plans} live={live} />
      </div>
      {drag && (
        <span
          className={cn("pointer-events-none fixed z-50 -translate-x-1/2 -translate-y-1/2 rounded px-1.5 py-0.5 text-[11px] font-semibold shadow-lg", FN_CHIP[drag.src.fn])}
          style={{ left: drag.x, top: drag.y }}
          aria-hidden
        >
          {drag.src.worker === "new" ? `+ ${FN_LABEL[drag.src.fn]}` : `${FN_LABEL[drag.src.fn]} ${drag.src.worker}`}
          {drag.over !== null ? ` → CPU ${drag.over}` : ""}
        </span>
      )}
    </Card>
  );
}

function WorkerChip({
  src,
  density,
  pending,
  selected,
  dragging,
  editable,
  onClick,
  pointer,
  liveCpu,
}: {
  src: Source;
  density: Density;
  pending: boolean;
  selected: boolean;
  dragging: boolean;
  editable: boolean;
  onClick: () => void;
  pointer: React.HTMLAttributes<HTMLElement>;
  liveCpu: number;
}) {
  const { fn, worker } = src;
  const short = fn === "upf" ? "U" : "S";
  const label = density === "roomy" ? `${FN_LABEL[fn]} ${worker}` : `${short}${worker}`;
  const title = `${workerName(fn, worker)}${pending ? (liveCpu >= 0 ? `: moved in the draft, runs on CPU ${liveCpu} until you deploy` : ": not deployed yet") : ": runs here"}${
    editable ? ". Drag it onto a CPU, or click to select it." : ""
  }`;
  return (
    <button
      type="button"
      aria-pressed={selected}
      aria-label={title}
      title={title}
      disabled={!editable}
      onClick={(e) => {
        e.stopPropagation();
        onClick();
      }}
      {...pointer}
      className={cn(
        "inline-flex touch-none items-center rounded font-semibold leading-4 select-none disabled:cursor-default",
        FN_CHIP[fn],
        density === "dense" ? "h-2.5 w-3 overflow-hidden px-0 text-[0px]" : density === "compact" ? "px-1 text-[10px]" : "px-1.5 text-[11px]",
        editable && "cursor-grab active:cursor-grabbing",
        pending && "outline-2 outline-offset-1 outline-dashed outline-warn",
        selected && "ring-2 ring-fg ring-offset-1 ring-offset-surface",
        dragging && "opacity-40",
      )}
    >
      {label}
    </button>
  );
}

function GhostChip({ fn, worker, density, to }: { fn: Fn; worker: number; density: Density; to: number }) {
  return (
    <span
      title={`${workerName(fn, worker)} runs here now; the draft moves it to CPU ${to}`}
      className={cn(
        "inline-flex items-center rounded border border-dashed leading-4 opacity-70",
        FN_OUTLINE[fn],
        density === "dense" ? "h-2.5 w-3 text-[0px]" : density === "compact" ? "px-1 text-[10px]" : "px-1.5 text-[11px]",
      )}
    >
      {density === "roomy" ? `${FN_LABEL[fn]} ${worker}` : `${fn === "upf" ? "U" : "S"}${worker}`}
    </span>
  );
}

const ROLE_LABEL: Record<string, string> = { s1u: "S1-U", n3: "N3", n6: "N6" };

function NicBadge({ n }: { n: CpuNIC }) {
  const roles = n.roles.map((r) => ROLE_LABEL[r] ?? r);
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-[11px] whitespace-nowrap",
        roles.length ? "border-info/50 bg-info-soft text-info" : "border-line bg-surface text-fg-muted",
      )}
      title={`${n.name}${n.via ? ` (over ${n.via})` : ""}: NUMA node ${n.node < 0 ? "unknown" : n.node}, ${n.rx_queues} receive / ${n.tx_queues} send queues, ${n.irqs.length} queue IRQs${
        roles.length ? `; carries ${roles.join(", ")}` : ""
      }`}
    >
      <span className="mono font-medium">{n.name}</span>
      {roles.length > 0 && <span className="font-semibold">{roles.join(" ")}</span>}
      <span className="opacity-75">{n.rx_queues}q</span>
    </span>
  );
}

function Legend({ density }: { density: Density }) {
  const chip = (cls: string, text: string) => <span className={cn("inline-flex items-center rounded px-1.5 text-[11px] font-semibold leading-4", cls)}>{text}</span>;
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-[11.5px] text-fg-muted">
      <span className="flex items-center gap-1.5">
        {chip(FN_CHIP.upf, density === "roomy" ? "UPF 0" : "U0")} UPF worker
      </span>
      <span className="flex items-center gap-1.5">
        {chip(FN_CHIP.sgwu, density === "roomy" ? "SGW-U 0" : "S0")} SGW-U relay
      </span>
      <span className="flex items-center gap-1.5">
        {chip("bg-accent text-accent-fg outline-2 outline-offset-1 outline-dashed outline-warn", "UPF 1")} not deployed yet
      </span>
      <span className="flex items-center gap-1.5">
        {chip("border border-dashed border-accent text-accent opacity-70", "UPF 1")} runs here until deployed
      </span>
      <span className="flex items-center gap-1.5">
        {chip("border border-accent text-accent", "UPF·m")} main thread
      </span>
      <span className="flex items-center gap-1.5">
        {chip("border border-line-strong bg-surface-3 text-fg-muted font-normal", "CP")} control plane · {chip("border border-line-strong bg-surface-3 text-fg-muted font-normal", "DB")} MongoDB
      </span>
      <span className="flex items-center gap-1.5">
        <span className="h-2 w-[3px] rounded-[1px] bg-info" /> NIC queue IRQ
      </span>
      <span className={cn("inline-block h-3.5 w-5 rounded-sm border border-line", HATCH)} /> kept for the control plane
      <span className="flex items-center gap-1" title="Per-CPU utilisation over the last few seconds">
        {HEAT_BG.map((bg, i) => (
          <span key={i} className={cn("inline-block h-3.5 w-5 rounded-sm border border-line", bg || "bg-surface")} title={HEAT_LEGEND[i]} />
        ))}
        <span className="ml-0.5">busy 0 → 100 %</span>
      </span>
    </div>
  );
}

function Findings({ findings }: { findings: Finding[] }) {
  const errors = findings.filter((f) => f.severity === "error");
  const warnings = findings.filter((f) => f.severity === "warning");
  return (
    <Callout
      tone={errors.length ? "err" : "warn"}
      title={[errors.length && `${errors.length} error${errors.length === 1 ? "" : "s"} (deploying is blocked)`, warnings.length && `${warnings.length} warning${warnings.length === 1 ? "" : "s"}`]
        .filter(Boolean)
        .join(" · ")}
    >
      <ul className="list-disc space-y-0.5 pl-4 text-[12.5px]">
        {[...errors, ...warnings].map((f, i) => (
          <li key={i} className={f.severity === "error" ? "text-err" : undefined}>
            {f.message}
          </li>
        ))}
      </ul>
    </Callout>
  );
}

function UserPlaneTable({ plans, live }: { plans: Record<Fn, FnPlan | undefined>; live: Record<Fn, Map<number, CpuThread>> }) {
  const rows = (["upf", "sgwu"] as Fn[]).filter((fn) => plans[fn] || live[fn].size);
  if (!rows.length) return null;
  return (
    <Table className="text-[12.5px]">
      <thead>
        <tr>
          <Th>Function</Th>
          <Th>Backend</Th>
          <Th>Workers (draft)</Th>
          <Th>Worker CPUs (draft)</Th>
          <Th>Running now</Th>
        </tr>
      </thead>
      <tbody>
        {rows.map((fn) => {
          const p = plans[fn];
          const s = slots(p);
          const now = [...live[fn].values()].sort((a, b) => a.worker - b.worker);
          return (
            <tr key={fn}>
              <Td className="font-medium">{FN_LABEL[fn]}</Td>
              <Td>{p?.backend ?? "—"}</Td>
              <Td>{!p ? "—" : s.auto ? "auto (up to four)" : Math.max(p.workers, s.cpus.length)}</Td>
              <Td className="mono">{p ? fmtList(s.cpus) || "any CPU" : "—"}</Td>
              <Td className="mono">
                {now.length
                  ? now.map((t) => `${t.name}→${pinnedCpu(t) >= 0 ? pinnedCpu(t) : fmtList(t.allowed)}`).join("  ")
                  : <span className="font-sans text-fg-subtle">no workers running</span>}
              </Td>
            </tr>
          );
        })}
      </tbody>
    </Table>
  );
}

/* ---------- Interfaces and threads (read-only) ---------- */

function InterfacesCard({ m }: { m: CpuMap }) {
  return (
    <Card>
      <CardHeader
        title="Network interfaces"
        description="Each device-backed interface with its NUMA node, queues and queue IRQs (where each may fire, and where it fires now). Shown only: EasyOpen5GS doesn't change IRQ affinity in this version (the driver or irqbalance sets it)."
      />
      {m.nics.length === 0 ? (
        <p className="px-4 py-3 text-[13px] text-fg-muted">No device-backed interface found.</p>
      ) : (
        <Table className="text-[12.5px]">
          <thead>
            <tr>
              <Th>Interface</Th>
              <Th>Carries</Th>
              <Th>NUMA node</Th>
              <Th>Queues</Th>
              <Th>Queue IRQs: may fire on → fires on</Th>
            </tr>
          </thead>
          <tbody>
            {m.nics.map((n) => (
              <tr key={n.name}>
                <Td>
                  <span className="mono font-medium">{n.name}</span>
                  <div className="text-[11px] text-fg-subtle">
                    {[n.via && `over ${n.via}`, n.driver, n.device].filter(Boolean).join(" · ")}
                  </div>
                </Td>
                <Td>{n.roles.length ? n.roles.map((r) => ROLE_LABEL[r] ?? r).join(", ") : <span className="text-fg-subtle">—</span>}</Td>
                <Td>{n.node < 0 ? <span className="text-fg-subtle">unknown</span> : n.node}</Td>
                <Td className="whitespace-nowrap">
                  {n.rx_queues} rx · {n.tx_queues} tx
                </Td>
                <Td className="min-w-[14rem]">
                  {n.via ? (
                    <span className="text-fg-subtle">as {n.via}</span>
                  ) : n.irqs.length === 0 ? (
                    <span className="text-fg-subtle">none found</span>
                  ) : (
                    <div className="flex flex-wrap gap-1">
                      {n.irqs.map((q) => (
                        <span key={q.irq} className="mono rounded bg-surface-3 px-1.5 py-0.5 text-[11px]" title={`IRQ ${q.irq} ${q.name}`}>
                          {q.name.replace(/^.*?-(?=(input|output|TxRx|rx|tx|comp))/i, "")} {fmtList(q.affinity)}→{q.effective.length ? fmtList(q.effective) : "?"}
                        </span>
                      ))}
                    </div>
                  )}
                </Td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
    </Card>
  );
}

const ROLE_NAME: Record<string, string> = {
  "upf-main": "UPF main thread",
  "upf-worker": "UPF worker",
  "sgwu-main": "SGW-U main thread",
  "sgwu-worker": "SGW-U relay",
  control: "Control plane",
  database: "Database",
};

function ThreadsCard({ m }: { m: CpuMap }) {
  const online = m.topology.online.length;
  return (
    <Card>
      <CardHeader
        title="Where the core runs"
        description={`The UPF's and SGW-U's threads, then each other Open5GS function and MongoDB: the CPUs each may run on and the one it last ran on. Shown only: the control plane's pinning isn't changed here in this version.${
          m.control_pinned.length ? ` Some of it is pinned to CPUs ${fmtList(m.control_pinned)}.` : " It may run on any CPU."
        }`}
      />
      {m.threads.length === 0 ? (
        <p className="px-4 py-3 text-[13px] text-fg-muted">No Open5GS function or MongoDB is running.</p>
      ) : (
        <Table className="text-[12.5px]">
          <thead>
            <tr>
              <Th>Thread</Th>
              <Th>What</Th>
              <Th>May run on</Th>
              <Th>Last ran on</Th>
            </tr>
          </thead>
          <tbody>
            {m.threads.map((t) => (
              <tr key={`${t.pid}-${t.tid}`}>
                <Td>
                  <span className="mono font-medium">{t.name}</span>
                  <div className="text-[11px] text-fg-subtle">
                    pid {t.pid}
                    {t.tid !== t.pid ? ` · tid ${t.tid}` : ""}
                    {t.threads > 1 ? ` · ${t.threads} threads` : ""}
                  </div>
                </Td>
                <Td>
                  {ROLE_NAME[t.role] ?? t.role}
                  {t.role === "control" || t.role === "database" ? ` (${t.nf === "mongod" ? "MongoDB" : t.nf.toUpperCase()})` : t.worker >= 0 ? ` ${t.worker}` : ""}
                </Td>
                <Td className="mono">{t.allowed.length >= online && online > 0 ? <span className="font-sans text-fg-muted">any CPU</span> : fmtList(t.allowed)}</Td>
                <Td className="mono">{t.last_cpu < 0 ? "—" : t.last_cpu}</Td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
    </Card>
  );
}
