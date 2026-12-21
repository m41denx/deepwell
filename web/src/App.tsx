import { useCallback, useEffect, useState } from "react";
import { Redirect, Route, Switch } from "wouter";
import { api, setUnauthorizedHandler, type AuthStatus, type User } from "./lib/api";
import { SSEProvider } from "./lib/sse";
import type { RepoKind } from "./lib/format";
import { Layout, DeepwellMark } from "./components/Layout";
import { SetupPage } from "./pages/SetupPage";
import { LoginPage } from "./pages/LoginPage";
import { DashboardPage } from "./pages/DashboardPage";
import { ExplorePage } from "./pages/ExplorePage";
import { InspectPage } from "./pages/InspectPage";
import { LibraryPage } from "./pages/LibraryPage";
import { RepoDetailPage } from "./pages/RepoDetailPage";
import { JobsPage } from "./pages/JobsPage";
import { SettingsPage } from "./pages/SettingsPage";

function normalizeKind(raw: string): RepoKind {
  return raw === "dataset" || raw === "datasets" ? "dataset" : "model";
}

export function App() {
  const [auth, setAuth] = useState<AuthStatus | null>(null);
  const [bootError, setBootError] = useState<string | null>(null);

  const checkAuth = useCallback(async () => {
    try {
      const status = await api.getAuthStatus();
      setAuth(status);
      setBootError(null);
    } catch (err) {
      setBootError(err instanceof Error ? err.message : "Unable to reach Deepwell server");
    }
  }, []);

  useEffect(() => {
    void checkAuth();
  }, [checkAuth]);

  useEffect(() => {
    setUnauthorizedHandler(() => {
      setAuth((prev) =>
        prev ? { ...prev, authenticated: false, user: undefined } : prev,
      );
    });
    return () => setUnauthorizedHandler(null);
  }, []);

  const handleAuthenticated = (user: User) => {
    setAuth({
      needs_setup: false,
      authenticated: true,
      user,
    });
  };

  const handleLogout = async () => {
    try {
      await api.logout();
    } catch {
      // Clear client state regardless
    }
    setAuth({
      needs_setup: false,
      authenticated: false,
    });
  };

  // Initial bootstrap loading screen
  if (!auth && !bootError) {
    return (
      <div className="flex min-h-dvh flex-col items-center justify-center bg-[#09090b] text-zinc-300">
        <DeepwellMark size="md" />
        <p className="mt-4 font-mono text-xs text-zinc-500">Connecting to Deepwell...</p>
      </div>
    );
  }

  // Server unreachable
  if (bootError && !auth) {
    return (
      <div className="flex min-h-dvh flex-col items-center justify-center bg-[#09090b] px-4 text-center text-zinc-200">
        <DeepwellMark size="md" />
        <div className="glass mt-6 max-w-md rounded-2xl p-6">
          <p className="font-mono text-xs uppercase tracking-[0.2em] text-[#ef4d4d]">
            Connection Error
          </p>
          <p className="mt-2 text-sm text-zinc-300">{bootError}</p>
          <button
            type="button"
            onClick={() => void checkAuth()}
            className="mt-4 inline-flex h-10 items-center rounded-xl bg-white px-4 text-xs font-medium text-zinc-950 cursor-pointer"
          >
            Retry
          </button>
        </div>
      </div>
    );
  }

  // First-run setup gate
  if (auth?.needs_setup) {
    return <SetupPage onComplete={handleAuthenticated} />;
  }

  // Login gate
  if (!auth?.authenticated) {
    return <LoginPage onLogin={handleAuthenticated} />;
  }

  // Authenticated operator console
  return (
    <SSEProvider enabled={auth.authenticated}>
      <Layout user={auth.user} onLogout={handleLogout}>
        <Switch>
          <Route path="/" component={DashboardPage} />
          <Route path="/explore" component={ExplorePage} />
          <Route path="/explore/:kind/:ns/:name">
            {(params) => (
              <InspectPage
                kind={normalizeKind(params.kind)}
                repoId={`${decodeURIComponent(params.ns)}/${decodeURIComponent(params.name)}`}
              />
            )}
          </Route>
          <Route path="/explore/:kind/:name">
            {(params) => (
              <InspectPage
                kind={normalizeKind(params.kind)}
                repoId={decodeURIComponent(params.name)}
              />
            )}
          </Route>
          <Route path="/library" component={LibraryPage} />
          <Route path="/library/:id">
            {(params) => <RepoDetailPage id={params.id} />}
          </Route>
          <Route path="/repos/:id">
            {(params) => <RepoDetailPage id={params.id} />}
          </Route>
          <Route path="/jobs" component={JobsPage} />
          <Route path="/settings" component={SettingsPage} />
          <Route path="/setup">
            <Redirect to="/" />
          </Route>
          <Route path="/login">
            <Redirect to="/" />
          </Route>
          <Route>
            <div className="glass rounded-2xl py-16 text-center">
              <p className="font-mono text-xs uppercase tracking-[0.2em] text-zinc-500">
                404
              </p>
              <h1 className="mt-2 text-xl font-semibold text-white">Page not found</h1>
              <a
                href="/"
                className="matte mt-4 inline-flex rounded-xl px-4 py-2 text-xs text-zinc-200"
              >
                Return to Dashboard
              </a>
            </div>
          </Route>
        </Switch>
      </Layout>
    </SSEProvider>
  );
}
