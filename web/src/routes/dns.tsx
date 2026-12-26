// DNS: everything about this core's DNS in one place. The EasyDNS servers
// it owns (claim, setup, roles, switchover, release, and this core as
// their source), the records it publishes to them, their network, a lookup
// tool, the handover that retires this core's own BIND, and, until then,
// that BIND itself. Centred tabs, History at the top right (the core plan's:
// the handover is a core deployment), actions in the bottom bar.
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";
import {
  ArrowRightLeft,
  FileText,
  Globe,
  Network,
  Search,
  Server,
  ServerCog,
} from "lucide-react";
import { Page } from "@/components/layout/AppShell";
import { PageHeader, Segmented } from "@/components/ui";
import { HistoryButton } from "@/components/history/SettingsHistory";
import { useEasyDNS } from "@/components/link/EasyDNSAdoptDialog";
import { EasyDNSCard } from "@/components/link/EasyDNSCard";
import { DNSLinkCard } from "@/components/link/DNSLinkCard";
import { RecordsTab } from "@/components/dns/RecordsTab";
import { NetworkTab } from "@/components/dns/NetworkTab";
import { LookupTab } from "@/components/dns/LookupTab";
import { BindTab } from "@/components/dns/BindTab";
import { HandoverTab } from "@/components/dns/HandoverTab";
import { DelegateNote } from "@/components/dns/DelegateNote";
import { api, unwrap } from "@/lib/api";
import { tabs, visibleTabs, type DNSTab } from "@/lib/dnspage";
import { useCan } from "@/lib/auth";

const icons: Record<DNSTab, ReactNode> = {
  servers: <Server />,
  records: <FileText />,
  network: <Network />,
  lookup: <Search />,
  handover: <ArrowRightLeft />,
  bind: <ServerCog />,
};

function TabLabel({ icon, text }: { icon: ReactNode; text: string }) {
  return (
    <span className="inline-flex items-center gap-1.5 [&>svg]:size-3.5">
      {icon}
      {text}
    </span>
  );
}

export function DNSPage() {
  const can = useCan();
  const navigate = useNavigate();
  const search = useSearch({ strict: false }) as { tab?: DNSTab };
  const ed = useEasyDNS(can("easydns.read"));
  const st = ed.data;
  const adopted = !!st?.adopted;
  const man = useQuery({
    queryKey: ["link-dns"],
    queryFn: () => unwrap(api.GET("/link/dns", { params: { query: {} } })),
  });
  const mode = man.data?.dns?.mode;
  const shown: DNSTab[] = visibleTabs(mode);
  const tab: DNSTab =
    search.tab && shown.includes(search.tab) ? search.tab : "servers";
  const setTab = (t: DNSTab) =>
    void navigate({
      to: "/dns",
      search: t === "servers" ? {} : { tab: t },
      replace: true,
    });

  return (
    <Page>
      <PageHeader
        icon={<Globe className="size-4.5" />}
        title="DNS"
        description="This core's DNS: the EasyDNS servers it owns and the records it publishes to them, their network, a lookup tool, and the handover that makes EasyDNS the only authoritative DNS (this core's BIND then only forwards to it). EasyDNS's own UI leaves all of this to the core that owns it."
        actions={<HistoryButton kind="core" />}
      />
      <DelegateNote />
      <div className="mb-4">
        <DNSLinkCard compact={tab !== "servers"} />
      </div>
      <div className="mb-4 flex justify-center">
        <Segmented<DNSTab>
          value={tab}
          onChange={setTab}
          options={shown.map((t) => ({
            value: t,
            label: <TabLabel icon={icons[t]} text={tabs[t].title} />,
            title: tabs[t].explain,
            disabled:
              !adopted &&
              (t === "network" || t === "lookup" || t === "handover"),
          }))}
        />
      </div>
      {tab === "servers" && (
        <div className="space-y-4">
          <EasyDNSCard />
          <DNSLinkCard section="checks" />
        </div>
      )}
      {tab === "records" && <RecordsTab status={st} />}
      {tab === "network" && <NetworkTab />}
      {tab === "lookup" && <LookupTab status={st} />}
      {tab === "handover" && <HandoverTab status={st} />}
      {tab === "bind" && <BindTab status={st} />}
    </Page>
  );
}
