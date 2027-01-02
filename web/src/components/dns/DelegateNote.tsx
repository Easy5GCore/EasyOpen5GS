// EasyManager owns the EasyDNS servers (an owner transfer): this core is
// their delegate. It keeps the DNS plan, the appliances and telecom DNS; the
// servers' network, HA pair, upgrades and the handover are EasyManager's, so
// this page shows them as "Managed by EasyManager" with Open EasyManager.
import { ExternalLink } from "lucide-react";
import { Button, Callout } from "@/components/ui";
import { useEasyDNS } from "@/components/link/EasyDNSAdoptDialog";
import { useCan } from "@/lib/auth";
import { isDelegate, type EasyDNSStatus } from "@/lib/easydns";

/** useDelegate is the delegate state of the EasyDNS servers this core adopted. */
export function useDelegate(): { delegate: boolean; name: string; url: string } {
  const can = useCan();
  const st: EasyDNSStatus | undefined = useEasyDNS(can("easydns.read")).data;
  const o = st?.owner;
  return { delegate: isDelegate(st), name: o?.name ?? "", url: o?.manager_url ?? "" };
}

/** OpenEasyManager links to EasyManager's web UI (nothing without its URL). */
export function OpenEasyManager({ url }: { url: string }) {
  if (!url) return null;
  return (
    <a href={url} target="_blank" rel="noreferrer">
      <Button size="sm" variant="outline">
        <ExternalLink className="size-3.5" /> Open EasyManager
      </Button>
    </a>
  );
}

/** DelegateNote is the note on the DNS page while EasyManager owns EasyDNS. */
export function DelegateNote({ what }: { what?: string }) {
  const { delegate, name, url } = useDelegate();
  if (!delegate) return null;
  return (
    <Callout tone="info" title={`Managed by EasyManager ${name}`} className="mb-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span>
          EasyManager owns the EasyDNS servers. This core is their delegate: it keeps the DNS plan, the appliances and telecom DNS.{" "}
          {what ?? "The servers' network, HA pair, upgrades and the handover"} are changed in EasyManager.
        </span>
        <OpenEasyManager url={url} />
      </div>
    </Callout>
  );
}
