// Small pieces of the subscriber pages: bit-rate inputs with Open5GS's
// units, bit-mask checkboxes, spec references, section cards, the QCI/5QI
// picker, and the core's data networks and slices.
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { api, unwrap } from "@/lib/api";
import { cn } from "@/lib/utils";
import { Card, CardHeader, Input, Select, Tip } from "@/components/ui";
import { Help } from "@/components/core/parts";
import { QCIS, UNITS, hasBit, setBit, setServerSessionDefaults, type AMBR, type Bitrate, type ServerSessionDefaults } from "@/lib/subscribers";

/** The DNNs, slices and PLMN the core offers: the deployed site's, else the draft's. */
export function useCoreOffer() {
  const st = useQuery({ queryKey: ["core-site"], queryFn: () => unwrap(api.GET("/core/site")), retry: false });
  // The server's per-DNN session defaults (an IMS DNN: QCI 5, ARP 1), so new
  // sessions in the form match what the API would store.
  useQuery({
    queryKey: ["subscriber-session-defaults"],
    queryFn: async () => {
      const d = (await unwrap(api.GET("/subscribers/session-defaults"))) as ServerSessionDefaults;
      setServerSessionDefaults(d);
      return d;
    },
    retry: false,
    staleTime: 60_000,
  });
  const site = st.data?.applied ?? st.data?.site;
  return {
    dnns: (site?.dnns ?? []).map((d) => d.name).filter(Boolean),
    slices: (site?.identity.slices ?? [{ sst: 1, sd: "" }]).map((s) => ({ sst: s.sst, sd: s.sd ?? "" })),
    mcc: site?.identity.mcc ?? "",
    mnc: site?.identity.mnc ?? "",
    plmn: site ? `${site.identity.mcc}${site.identity.mnc}` : "",
    loaded: !!st.data,
    /** The site answered or failed: the offer will not change now. */
    settled: !st.isPending,
  };
}

/** Spec is a standards reference beside a title, e.g. TS 29.272 7.3.29. */
export function Spec({ children }: { children: ReactNode }) {
  return (
    <span className="ml-2 inline-flex items-center rounded border border-line px-1.5 py-px align-middle font-mono text-[10.5px] font-normal tracking-normal text-fg-subtle normal-case">
      {children}
    </span>
  );
}

/** Section is one card of the subscriber editor. */
export function Section({
  title,
  spec,
  description,
  actions,
  children,
  className,
}: {
  title: ReactNode;
  spec?: string;
  description?: ReactNode;
  actions?: ReactNode;
  children: ReactNode;
  className?: string;
}) {
  return (
    <Card className={cn("min-w-0", className)}>
      <CardHeader
        title={
          <span className="inline-flex flex-wrap items-center">
            {title}
            {spec && <Spec>{spec}</Spec>}
          </span>
        }
        description={description}
        actions={actions}
      />
      <div className="min-w-0 p-4">{children}</div>
    </Card>
  );
}

/** Label with an explanation tooltip, used as a Field label replacement. */
export function FieldLabel({ label, help, spec }: { label: string; help?: ReactNode; spec?: string }) {
  return (
    <span className="mb-1 flex items-center gap-1.5 text-xs font-medium text-fg-muted">
      {label}
      {help && <Help>{help}</Help>}
      {spec && <span className="font-mono text-[10.5px] text-fg-subtle">{spec}</span>}
    </span>
  );
}

/** F is a form field: label (with help), control, then the error or a hint. */
export function F({
  label,
  help,
  spec,
  hint,
  error,
  children,
  className,
}: {
  label: string;
  help?: ReactNode;
  spec?: string;
  hint?: ReactNode;
  error?: string;
  children: ReactNode;
  className?: string;
}) {
  return (
    <div className={cn("flex min-w-0 flex-col", className)}>
      <FieldLabel label={label} help={help} spec={spec} />
      {children}
      {error ? (
        <p className="mt-1 text-xs break-words text-err">{error}</p>
      ) : hint ? (
        <p className="mt-1 text-xs break-words text-fg-subtle">{hint}</p>
      ) : null}
    </div>
  );
}

/** RateInput edits an Open5GS bit rate: a whole number and a unit. */
export function RateInput({
  value,
  onChange,
  invalid,
  label,
}: {
  value: Bitrate;
  onChange: (b: Bitrate) => void;
  invalid?: boolean;
  label: string;
}) {
  return (
    <div className="flex min-w-0 gap-1.5">
      <Input
        type="number"
        inputMode="numeric"
        min={0}
        aria-label={`${label} value`}
        className="mono min-w-0 flex-1"
        value={Number.isFinite(value.value) ? value.value : ""}
        aria-invalid={invalid || undefined}
        onChange={(e) => {
          const n = parseInt(e.target.value, 10);
          onChange({ ...value, value: Number.isNaN(n) ? 0 : n });
        }}
      />
      <Select
        aria-label={`${label} unit`}
        className="w-26 shrink-0"
        value={value.unit}
        onChange={(e) => onChange({ ...value, unit: Number(e.target.value) })}
      >
        {UNITS.map((u) => (
          <option key={u.value} value={u.value}>
            {u.label}
          </option>
        ))}
      </Select>
    </div>
  );
}

/** AMBRInputs edits an uplink/downlink pair. */
export function AMBRInputs({
  value,
  onChange,
  errors,
  path,
  what,
  optional,
}: {
  value: AMBR;
  onChange: (a: AMBR) => void;
  errors: Record<string, string>;
  /** The error path prefix, e.g. "ambr" or "slices.0.sessions.1.ambr". */
  path: string;
  /** What the rate limits, for the help text. */
  what: string;
  optional?: boolean;
}) {
  return (
    <div className="grid min-w-0 gap-4 sm:grid-cols-2">
      <F
        label="Uplink"
        help={`The most ${what} may send towards the network (phone → core), averaged over time. ${optional ? "0 = not set." : ""}`}
        error={errors[`${path}.uplink`]}
      >
        <RateInput label="Uplink" value={value.uplink} invalid={!!errors[`${path}.uplink`]} onChange={(b) => onChange({ ...value, uplink: b })} />
      </F>
      <F
        label="Downlink"
        help={`The most ${what} may receive from the network (core → phone). ${optional ? "0 = not set." : ""}`}
        error={errors[`${path}.downlink`]}
      >
        <RateInput label="Downlink" value={value.downlink} invalid={!!errors[`${path}.downlink`]} onChange={(b) => onChange({ ...value, downlink: b })} />
      </F>
    </div>
  );
}

/** Check is a labelled checkbox. */
export function Check({
  checked,
  onChange,
  children,
  help,
  className,
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
  children: ReactNode;
  help?: ReactNode;
  className?: string;
}) {
  const box = (
    <label className={cn("flex min-w-0 cursor-pointer items-start gap-2 text-[13px]", className)}>
      <input
        type="checkbox"
        className="mt-0.5 size-3.5 shrink-0 accent-[var(--accent)]"
        checked={checked}
        onChange={(e) => onChange(e.target.checked)}
      />
      <span className="min-w-0 break-words">{children}</span>
    </label>
  );
  return help ? <Tip content={help}>{box}</Tip> : box;
}

/** BitChecks edits a bit mask as one checkbox per known bit; unknown bits
 * are kept as they are. */
export function BitChecks({
  mask,
  bits,
  onChange,
}: {
  mask: number;
  bits: readonly { bit: number; label: string; help?: string }[];
  onChange: (m: number) => void;
}) {
  return (
    <div className="grid min-w-0 gap-x-6 gap-y-1.5 sm:grid-cols-2">
      {bits.map((b) => (
        <Check key={b.bit} checked={hasBit(mask, b.bit)} help={b.help} onChange={(v) => onChange(setBit(mask, b.bit, v))}>
          <span className="mr-1.5 font-mono text-[11px] text-fg-subtle">bit {b.bit}</span>
          {b.label}
        </Check>
      ))}
    </div>
  );
}

/** QciSelect picks a standardized QCI/5QI, or keeps a non-standard one. */
export function QciSelect({
  value,
  onChange,
  invalid,
  label = "QCI / 5QI",
}: {
  value: number;
  onChange: (v: number) => void;
  invalid?: boolean;
  label?: string;
}) {
  const known = QCIS.some((q) => q.value === value);
  return (
    <Select aria-label={label} className="w-full min-w-0" value={value} aria-invalid={invalid || undefined} onChange={(e) => onChange(Number(e.target.value))}>
      {!known && <option value={value}>{value} (non-standard)</option>}
      <optgroup label="Non-GBR (best effort with priority)">
        {QCIS.filter((q) => !q.gbr).map((q) => (
          <option key={q.value} value={q.value}>
            {q.value} · {q.label}
          </option>
        ))}
      </optgroup>
      <optgroup label="GBR (guaranteed bit rate)">
        {QCIS.filter((q) => q.gbr).map((q) => (
          <option key={q.value} value={q.value}>
            {q.value} · {q.label}
          </option>
        ))}
      </optgroup>
    </Select>
  );
}

/** Num is a whole-number input. */
export function Num({
  value,
  onChange,
  min,
  max,
  invalid,
  label,
  className,
}: {
  value: number;
  onChange: (v: number) => void;
  min?: number;
  max?: number;
  invalid?: boolean;
  label: string;
  className?: string;
}) {
  return (
    <Input
      type="number"
      inputMode="numeric"
      aria-label={label}
      className={cn("mono", className)}
      min={min}
      max={max}
      value={Number.isFinite(value) ? value : ""}
      aria-invalid={invalid || undefined}
      onChange={(e) => {
        const n = parseInt(e.target.value, 10);
        onChange(Number.isNaN(n) ? 0 : n);
      }}
    />
  );
}
