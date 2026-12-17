// "Network functions": a grid of tiles, one per Open5GS function of this
// core (dot, name, status on the right) and one per other service the
// appliance runs (MongoDB, BIND, FRR, chrony …), with the problems Health
// found listed under it.
import { Link } from "@tanstack/react-router";
import { useCan } from "@/lib/auth";
import { nfInfo } from "@/lib/core";
import { coreProblems, healthWord, nfHealth, type Health } from "@/lib/corehealth";
import { cn } from "@/lib/utils";
import { Dot, Tip } from "@/components/ui";
import { unitTitle } from "@/lib/servicegroups";
import { serviceLabel, serviceTone, useServices } from "@/routes/services";
import type { Overview } from "./data";
import { drill } from "./parts";

const tone = { ok: "ok", warn: "warn", err: "err", off: "neutral" } as const;
const wordTone = {
  ok: "text-ok",
  warn: "text-warn",
  err: "text-err",
  neutral: "text-fg-subtle",
  info: "text-accent",
} as const;

function Tile({ t, name, status, tip }: { t: keyof typeof wordTone; name: string; status: string; tip: string }) {
  return (
    <Tip content={tip}>
      <div className="flex min-w-0 cursor-default items-center gap-2.5 rounded-md bg-surface-2/60 px-3 py-2 text-[13px]">
        <Dot tone={t} />
        <span className="min-w-0 flex-1 truncate font-medium">{name}</span>
        <span className={cn("shrink-0 text-[12px]", wordTone[t])}>{status}</span>
      </div>
    </Tip>
  );
}

export function Functions({ o }: { o: Overview }) {
  const can = useCan();
  const services = useServices();
  const nfs = (o.status.nfs ?? []).filter((n) => nfHealth(n) !== "off");
  const units = new Set((o.status.nfs ?? []).map((n) => n.unit));
  const others = can("services.read")
    ? (services.data ?? []).filter(
        (s) => s.load_state !== "not-found" && !units.has(s.name) && !/^open5gs-/.test(s.name),
      )
    : [];
  const problems = coreProblems(o.status);
  const up = nfs.filter((n) => nfHealth(n) === "ok").length;
  return (
    <div className="panel mb-4">
      <div className="flex items-center gap-3 px-4 py-2.5">
        <h2 className="label-caps">Network functions</h2>
        {nfs.length > 0 && (
          <span className="inline-flex items-center gap-1.5 text-[12px] text-fg-muted">
            <Dot tone={up === nfs.length ? "ok" : "warn"} />
            {up}/{nfs.length} healthy
          </span>
        )}
        <span className="ml-auto flex items-center gap-4">
          <Link to="/health" className={drill}>
            Details
          </Link>
          {can("services.read") && (
            <Link to="/services" className={drill}>
              Manage
            </Link>
          )}
        </span>
      </div>
      <div className="grid gap-2 border-t border-line p-3 sm:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-4">
        {nfs.map((n) => {
          const h: Health = nfHealth(n);
          const mine = problems.filter((p) => p.nf === n.nf);
          return (
            <Tile
              key={n.nf}
              t={tone[h]}
              name={n.title}
              status={healthWord[h]}
              tip={`${n.title}: ${nfInfo(n.nf).name}. ${mine.length ? mine.map((p) => p.text).join(" · ") : `${nfInfo(n.nf).what} (${n.unit})`}`}
            />
          );
        })}
        {others.map((s) => (
          <Tile
            key={s.name}
            t={serviceTone(s)}
            name={unitTitle(s)}
            status={serviceLabel(s).replace(/ \(.*\)$/, "")}
            tip={`${s.name}: ${serviceLabel(s)}`}
          />
        ))}
      </div>
      {problems.length > 0 && (
        <ul className="space-y-0.5 border-t border-line px-4 py-2.5 text-[12.5px]">
          {problems.slice(0, 6).map((p) => (
            <li key={p.where + p.text} className={p.tone === "err" ? "text-err" : "text-warn"}>
              <span className="font-medium">{p.where}:</span> {p.text}
            </li>
          ))}
          {problems.length > 6 && <li className="text-fg-muted">and {problems.length - 6} more on the Health page</li>}
        </ul>
      )}
    </div>
  );
}
