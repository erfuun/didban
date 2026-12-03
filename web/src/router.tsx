import {
  Outlet,
  createRootRoute,
  createRoute,
  createRouter,
} from "@tanstack/react-router";
import { EmptyState } from "@sakaniui/react";
import { getMe } from "./api/client";
import { Layout } from "./components/Layout";
import { copy, describeError } from "./copy";
import { ActionsPage, RunPage } from "./pages/Actions";
import { AlertsPage } from "./pages/Alerts";
import { AppPage } from "./pages/App";
import { DatabasePage } from "./pages/Database";
import { ErrorDetailPage } from "./pages/ErrorDetail";
import { ErrorsPage } from "./pages/Errors";
import { HostPage } from "./pages/Host";
import { Login } from "./pages/Login";
import { LogsPage } from "./pages/Logs";
import { stripDefaults, validateLogsSearch } from "./logsSearch";
import {
  stripErrorsDefaults,
  stripHostDefaults,
  stripPerfDefaults,
  validateErrorsSearch,
  validateHostSearch,
  validatePerfSearch,
} from "./routeSearch";
import { Overview } from "./pages/Overview";
import { PerformancePage } from "./pages/Performance";
import { ServicePage } from "./pages/Service";
import { SettingsPage } from "./pages/Settings";

function NotFound() {
  return (
    <EmptyState
      type="no-results"
      title={copy.notFound.title}
      description={copy.notFound.body}
      actionLabel={copy.notFound.back}
      onAction={() => void router.navigate({ to: "/" })}
    />
  );
}

function RouteError({ error }: { error: unknown }) {
  return (
    <div role="alert">
      <EmptyState type="error" description={describeError(error)} />
    </div>
  );
}

const rootRoute = createRootRoute({ component: Outlet });

const loginRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/login",
  component: Login,
});

// Everything except /login needs a session. A missing session redirects to /login
// from inside the API client; this only stops the shell from rendering meanwhile.
const shellRoute = createRoute({
  getParentRoute: () => rootRoute,
  id: "shell",
  beforeLoad: async () => {
    await getMe();
  },
  component: Layout,
  errorComponent: RouteError,
});

const routes = [
  createRoute({
    getParentRoute: () => shellRoute,
    path: "/",
    component: Overview,
  }),
  createRoute({
    getParentRoute: () => shellRoute,
    path: "/apps/$project",
    component: AppPage,
  }),
  createRoute({
    getParentRoute: () => shellRoute,
    path: "/apps/$project/$service",
    component: ServicePage,
  }),
  createRoute({
    getParentRoute: () => shellRoute,
    path: "/logs",
    validateSearch: validateLogsSearch,
    // Keep default values out of the URL so shared links stay short.
    search: {
      middlewares: [
        ({ search, next }) => stripDefaults(next(search)) as typeof search,
      ],
    },
    component: LogsPage,
  }),
  createRoute({
    getParentRoute: () => shellRoute,
    path: "/database",
    component: DatabasePage,
  }),
  createRoute({
    getParentRoute: () => shellRoute,
    path: "/alerts",
    component: AlertsPage,
  }),
  createRoute({
    getParentRoute: () => shellRoute,
    path: "/actions",
    component: ActionsPage,
  }),
  createRoute({
    getParentRoute: () => shellRoute,
    path: "/actions/$id",
    component: RunPage,
  }),
  createRoute({
    getParentRoute: () => shellRoute,
    path: "/settings",
    component: SettingsPage,
  }),
  createRoute({
    getParentRoute: () => shellRoute,
    path: "/errors",
    validateSearch: validateErrorsSearch,
    search: {
      middlewares: [
        ({ search, next }) =>
          stripErrorsDefaults(next(search)) as typeof search,
      ],
    },
    component: ErrorsPage,
  }),
  createRoute({
    getParentRoute: () => shellRoute,
    path: "/errors/$id",
    component: ErrorDetailPage,
  }),
  createRoute({
    getParentRoute: () => shellRoute,
    path: "/performance",
    validateSearch: validatePerfSearch,
    search: {
      middlewares: [
        ({ search, next }) => stripPerfDefaults(next(search)) as typeof search,
      ],
    },
    component: PerformancePage,
  }),
  createRoute({
    getParentRoute: () => shellRoute,
    path: "/hosts/$host",
    validateSearch: validateHostSearch,
    search: {
      middlewares: [
        ({ search, next }) => stripHostDefaults(next(search)) as typeof search,
      ],
    },
    component: HostPage,
  }),
  createRoute({
    getParentRoute: () => shellRoute,
    path: "$",
    component: NotFound,
  }),
];

const routeTree = rootRoute.addChildren([
  loginRoute,
  shellRoute.addChildren(routes),
]);

export const router = createRouter({ routeTree, defaultPreload: "intent" });

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}
