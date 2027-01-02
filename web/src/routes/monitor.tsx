// Monitor: the continuous network monitor under Speed tests. The operator picks
// a connected UE and a direction and watches live throughput, latency and
// jitter until they stop it. The fixed-duration counterpart is iperf3's Run test.
import { Activity } from "lucide-react";
import { Page } from "@/components/layout/AppShell";
import { PageHeader } from "@/components/ui";
import { SpeedToolSwitch } from "@/components/speedtests/ToolSwitch";
import { Monitor } from "@/components/netmon/Monitor";

export function MonitorPage() {
  return (
    <Page wide>
      <PageHeader
        icon={<Activity className="size-4.5" />}
        title="Speed tests"
        description="Monitor: a continuous one-way download or upload toward a connected phone, with live throughput, round-trip time, jitter and loss, until you stop it."
      />
      <SpeedToolSwitch value="monitor" />
      <Monitor />
    </Page>
  );
}
