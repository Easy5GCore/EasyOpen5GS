import { BASE, EMBED, withBase } from "@/lib/base";
import { notifyAuth } from "@/lib/embed";
import { lazy, Suspense } from "react";
import {
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  redirect,
} from "@tanstack/react-router";
import type { QueryClient } from "@tanstack/react-query";
import { AppShell } from "@/components/layout/AppShell";
import { Spinner } from "@/components/ui";
import { fetchMe, meKey } from "@/lib/auth";
import { api } from "@/lib/api";
import { LoginPage } from "@/routes/login";
import { SetupPage } from "@/routes/setup";
import { SecuritySetupPage } from "@/routes/security-setup";
import { validateSpeedSearch } from "@/lib/speedtests";
import { validateIPerfSearch } from "@/lib/iperf";
import { validateHASearch } from "@/lib/hapage";
import { validateNetworkSearch } from "@/lib/networktabs";
import { validateDNSSearch } from "@/lib/dnspage";
import { validateConfigSearch, validateTabSearch } from "@/lib/sections";
import { validateDashboardsSearch, validateLogsSearch, validateSystemSearch } from "@/lib/routesearch";
import { RestorePage } from "@/components/backup/RestoreProgress";

// Every signed-in page loads on demand (the app shell's Suspense shows a
// spinner meanwhile): several pull in Monaco or other large modules, and the
// first page load should fetch only the shell and the page it opens. Search
// validators come from lib/routesearch so the router needn't load a page to
// check its URL.
const page = <M,>(load: () => Promise<M>, pick: (m: M) => React.ComponentType) =>
  lazy(() => load().then((m) => ({ default: pick(m) })));
const OverviewPage = page(() => import("@/routes/overview"), (m) => m.OverviewPage);
const HealthPage = page(() => import("@/routes/health"), (m) => m.HealthPage);
const ServicesPage = page(() => import("@/routes/services"), (m) => m.ServicesPage);
const LogsPage = page(() => import("@/routes/logs"), (m) => m.LogsPage);
const ConfigIndexPage = page(() => import("@/routes/config-index"), (m) => m.ConfigIndexPage);
const JobsPage = page(() => import("@/routes/jobs"), (m) => m.JobsPage);
const JobPage = page(() => import("@/routes/jobs"), (m) => m.JobPage);
const AuditPage = page(() => import("@/routes/audit"), (m) => m.AuditPage);
const UsersPage = page(() => import("@/routes/users"), (m) => m.UsersPage);
const ServiceAccountsPage = page(() => import("@/routes/service-accounts"), (m) => m.ServiceAccountsPage);
const OwnerPage = page(() => import("@/routes/owner"), (m) => m.OwnerPage);
const ProfilePage = page(() => import("@/routes/profile"), (m) => m.ProfilePage);
const SecretsPage = page(() => import("@/routes/secrets"), (m) => m.SecretsPage);
const CoreSetupPage = page(() => import("@/routes/core-setup"), (m) => m.CoreSetupPage);
const SubscribersPage = page(() => import("@/routes/subscribers"), (m) => m.SubscribersPage);
const SubscriberDetailPage = page(() => import("@/routes/subscriber-detail"), (m) => m.SubscriberDetailPage);
const SUCIPage = page(() => import("@/routes/suci"), (m) => m.SUCIPage);
const NetworkPage = page(() => import("@/routes/network"), (m) => m.NetworkPage);
const SystemPage = page(() => import("@/routes/system"), (m) => m.SystemPage);
const HAPage = page(() => import("@/routes/ha"), (m) => m.HAPage);
const DashboardsPage = page(() => import("@/routes/dashboards"), (m) => m.DashboardsPage);
const RadioAccessPage = page(() => import("@/routes/ran"), (m) => m.RadioAccessPage);
const DataNetworksPage = page(() => import("@/routes/dnn"), (m) => m.DataNetworksPage);
const IPerfPage = page(() => import("@/routes/iperf"), (m) => m.IPerfPage);
const MonitorPage = page(() => import("@/routes/monitor"), (m) => m.MonitorPage);
const SpeedTestsPage = page(() => import("@/routes/speedtests"), (m) => m.SpeedTestsPage);
const IMSVoicePage = page(() => import("@/routes/ims"), (m) => m.IMSVoicePage);
const DNSPage = page(() => import("@/routes/dns"), (m) => m.DNSPage);

// The component workspace pulls in Monaco; load it on demand.
const ComponentPage = lazy(() =>
  import("@/routes/component").then((m) => ({ default: m.ComponentPage })),
);

// The built-in documentation carries its pages and diagrams; load on demand.
const DocsPage = lazy(() =>
  import("@/routes/docs").then((m) => ({ default: m.DocsPage })),
);

// The API reference reads the live OpenAPI document and bundles the
// try-it console's JSON editor; load on demand.
const ApiDocsPage = lazy(() =>
  import("@/routes/api-docs").then((m) => ({ default: m.ApiDocsPage })),
);
const ApiOperationPage = lazy(() =>
  import("@/routes/api-docs").then((m) => ({ default: m.ApiOperationPage })),
);

export function makeRouter(qc: QueryClient) {
  const root = createRootRoute({ component: () => <Outlet /> });

  const login = createRoute({
    getParentRoute: () => root,
    path: "/login",
    component: LoginPage,
    validateSearch: (s: Record<string, unknown>): { next?: string } =>
      typeof s.next === "string" ? { next: s.next } : {},
  });
  const setup = createRoute({
    getParentRoute: () => root,
    path: "/setup",
    component: SetupPage,
  });
  // A full restore's progress: no sign-in (the restore ends every session).
  const restore = createRoute({
    getParentRoute: () => root,
    path: "/restore",
    component: RestorePage,
  });
  const securitySetup = createRoute({
    getParentRoute: () => root,
    path: "/security-setup",
    component: SecuritySetupPage,
    beforeLoad: async () => {
      const me = await qc.fetchQuery({
        queryKey: meKey,
        queryFn: fetchMe,
        staleTime: 0,
      });
      if (!me) throw redirect({ to: "/login" });
      if (!me.mfa_setup_required) throw redirect({ to: "/" });
    },
  });

  const app = createRoute({
    getParentRoute: () => root,
    id: "app",
    beforeLoad: async ({ location }) => {
      const me = await qc.fetchQuery({
        queryKey: meKey,
        queryFn: fetchMe,
        staleTime: 60_000,
      });
      if (!me) {
        // Framed by EasyManager: it signs in (owner SSO); there is no sign-in page here.
        if (EMBED) {
          notifyAuth();
          throw redirect({ to: "/embed-signin" });
        }
        const { data } = await api.GET("/setup/status");
        if (data?.needs_setup) throw redirect({ to: "/setup" });
        throw redirect({
          href: withBase(`/login?next=${encodeURIComponent(location.href)}`),
        });
      }
      if (me.mfa_setup_required) throw redirect({ to: "/security-setup" });
      return { me };
    },
    component: () => (
      <AppShell>
        <Suspense
          fallback={
            <div className="grid h-64 place-items-center">
              <Spinner />
            </div>
          }
        >
          <Outlet />
        </Suspense>
      </AppShell>
    ),
  });

  const route = <P extends string>(path: P, component: () => React.ReactNode) =>
    createRoute({ getParentRoute: () => app, path, component });

  const embedSignin = createRoute({
    getParentRoute: () => root,
    path: "/embed-signin",
    component: () => (
      <div className="grid h-full place-items-center p-8 text-sm text-fg-muted" data-embed-auth>
        Waiting for EasyManager to sign you in…
      </div>
    ),
  });

  const tree = root.addChildren([
    embedSignin,
    login,
    setup,
    restore,
    securitySetup,
    app.addChildren([
      route("/", () => <OverviewPage />),
      route("/health", () => <HealthPage />),
      route("/services", () => <ServicesPage />),
      createRoute({
        getParentRoute: () => app,
        path: "/logs",
        component: () => <LogsPage />,
        validateSearch: validateLogsSearch,
      }),
      route("/core", () => <CoreSetupPage />),
      route("/subscribers", () => <SubscribersPage />),
      route("/subscribers/$imsi", () => <SubscriberDetailPage />),
      createRoute({
        getParentRoute: () => app,
        path: "/suci",
        component: () => <SUCIPage />,
        validateSearch: validateTabSearch("/suci"),
      }),
      createRoute({
        getParentRoute: () => app,
        path: "/ran",
        component: () => <RadioAccessPage />,
        validateSearch: validateTabSearch("/ran"),
      }),
      createRoute({
        getParentRoute: () => app,
        path: "/dnn",
        component: () => <DataNetworksPage />,
        validateSearch: validateTabSearch("/dnn"),
      }),
      createRoute({
        getParentRoute: () => app,
        path: "/ims",
        component: () => <IMSVoicePage />,
        validateSearch: validateTabSearch("/ims"),
      }),
      createRoute({
        getParentRoute: () => app,
        path: "/speedtests",
        component: () => <SpeedTestsPage />,
        validateSearch: validateSpeedSearch,
      }),
      createRoute({
        getParentRoute: () => app,
        path: "/speedtests/iperf",
        component: () => <IPerfPage />,
        validateSearch: validateIPerfSearch,
      }),
      route("/speedtests/monitor", () => <MonitorPage />),
      // iperf3 lives under Speed tests; the old address still works.
      createRoute({
        getParentRoute: () => app,
        path: "/iperf",
        validateSearch: validateIPerfSearch,
        beforeLoad: ({ search }) => {
          throw redirect({ to: "/speedtests/iperf", search, replace: true });
        },
      }),
      createRoute({
        getParentRoute: () => app,
        path: "/network",
        component: () => <NetworkPage />,
        validateSearch: validateNetworkSearch,
      }),
      createRoute({
        getParentRoute: () => app,
        path: "/dns",
        component: () => <DNSPage />,
        validateSearch: validateDNSSearch,
      }),
      createRoute({
        getParentRoute: () => app,
        path: "/system",
        component: () => <SystemPage />,
        validateSearch: validateSystemSearch,
        // High availability moved to its own page; the old address still works.
        beforeLoad: ({ search }) => {
          if (search.tab === "ha") throw redirect({ to: "/ha", replace: true });
        },
      }),
      createRoute({
        getParentRoute: () => app,
        path: "/ha",
        component: () => <HAPage />,
        validateSearch: validateHASearch,
      }),
      route("/config", () => <ConfigIndexPage />),
      createRoute({
        getParentRoute: () => app,
        path: "/config/$component",
        component: () => <ComponentPage />,
        validateSearch: validateConfigSearch,
      }),
      createRoute({
        getParentRoute: () => app,
        path: "/dashboards",
        component: () => <DashboardsPage />,
        validateSearch: validateDashboardsSearch,
      }),
      route("/jobs", () => <JobsPage />),
      route("/jobs/$id", () => <JobPage />),
      route("/audit", () => <AuditPage />),
      createRoute({
        getParentRoute: () => app,
        path: "/users",
        component: () => <UsersPage />,
        validateSearch: validateTabSearch("/users"),
      }),
      route("/service-accounts", () => <ServiceAccountsPage />),
      route("/owner", () => <OwnerPage />),
      route("/profile", () => <ProfilePage />),
      route("/secrets", () => <SecretsPage />),
      route("/docs", () => <DocsPage />),
      route("/docs/$section/$slug", () => <DocsPage />),
      // Static "api" segment: ranks above /docs/$section/$slug.
      route("/docs/api", () => <ApiDocsPage />),
      route("/docs/api/$operationId", () => <ApiOperationPage />),
    ]),
  ]);

  return createRouter({
    routeTree: tree,
    basepath: BASE || undefined,
    defaultPreload: "intent",
    context: {},
  });
}

declare module "@tanstack/react-router" {
  interface Register {
    router: ReturnType<typeof makeRouter>;
  }
}
