import { useCallback, useEffect, useState } from "react";
import { Redirect, Route, Switch, useLocation } from "wouter";
import { api, setUnauthorizedHandler, type AuthStatus } from "@/lib/api";
import { SSEProvider } from "@/lib/sse";
import { Layout } from "@/components/Layout";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { SetupPage } from "@/pages/SetupPage";
import { LoginPage } from "@/pages/LoginPage";
import { DashboardPage } from "@/pages/DashboardPage";
import { ExplorePage } from "@/pages/ExplorePage";
import { InspectPage } from "@/pages/InspectPage";
import { LibraryPage } from "@/pages/LibraryPage";
import { RepoDetailPage } from "@/pages/RepoDetailPage";
import { ActivityPage } from "@/pages/ActivityPage";
import { SettingsPage } from "@/pages/SettingsPage";

export function App() {
  const [location, setLocation] = useLocation();
  const [auth, setAuth] = useState<AuthStatus | null>(null);
  const [loading, setLoading] = useState(true);
  const [bootError, setBootError] = useState<string | null>(null);

  const refreshAuth = useCallback(async () => {
    try {
      const status = await api.getAuthStatus();
      setAuth(status);
      setBootError(null);
    } catch (err) {
      setBootError(err instanceof Error ? err.message : "Unable to reach Deepwell server");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void refreshAuth();
  }, [refreshAuth]);

  useEffect(() => {
    setUnauthorizedHandler(() => {
      setAuth((prev) =>
        prev ? { ...prev, authenticated: false, user: undefined } : prev,
      );
      if (location !== "/login" && location !== "/setup") {
        setLocation("/login");
      }
    });
    return () => setUnauthorizedHandler(null);
  }, [location, setLocation]);

  const handleLogout = async () => {
    try {
      await api.logout();
    } finally {
      setAuth((prev) =>
        prev ? { ...prev, authenticated: false, user: undefined } : prev,
      );
      setLocation("/login");
    }
  };

  if (loading) {
    return (
      <div className="flex min-h-dvh items-center justify-center bg-[#09090b] text-zinc-400">
        <span className="font-mono text-xs">Loading...</span>
      </div>
    );
  }

  if (bootError || !auth) {
    return (
      <div className="flex min-h-dvh items-center justify-center bg-[#09090b] p-4">
        <Card className="w-full max-w-md">
          <CardHeader>
            <CardTitle className="text-[#ef4d4d]">Connection Error</CardTitle>
          </CardHeader>
          <CardContent className="space-y-4">
            <p className="text-sm text-zinc-300">
              {bootError ?? "Deepwell backend did not respond."}
            </p>
            <Button type="button" onClick={() => void refreshAuth()}>
              Retry
            </Button>
          </CardContent>
        </Card>
      </div>
    );
  }

  if (auth.needs_setup) {
    return (
      <Switch>
        <Route path="/setup">
          <SetupPage
            onComplete={async () => {
              await refreshAuth();
              setLocation("/");
            }}
          />
        </Route>
        <Route>{() => <Redirect to="/setup" />}</Route>
      </Switch>
    );
  }

  if (!auth.authenticated) {
    return (
      <Switch>
        <Route path="/login">
          <LoginPage
            onSuccess={async () => {
              await refreshAuth();
              setLocation("/");
            }}
          />
        </Route>
        <Route>{() => <Redirect to="/login" />}</Route>
      </Switch>
    );
  }

  return (
    <SSEProvider enabled={auth.authenticated}>
      <Layout user={auth.user} onLogout={handleLogout}>
        <Switch>
          <Route path="/" component={DashboardPage} />
          <Route path="/explore" component={ExplorePage} />
          <Route path="/explore/:kind/:ns/:name">
            {(params) => (
              <InspectPage
                kind={params.kind}
                ns={params.ns}
                name={params.name}
              />
            )}
          </Route>
          <Route path="/library" component={LibraryPage} />
          <Route path="/library/:id">
            {(params) => <RepoDetailPage id={params.id} />}
          </Route>
          <Route path="/activity" component={ActivityPage} />
          <Route path="/jobs">{() => <Redirect to="/activity" />}</Route>
          <Route path="/settings" component={SettingsPage} />
          <Route path="/setup">{() => <Redirect to="/" />}</Route>
          <Route path="/login">{() => <Redirect to="/" />}</Route>
          <Route>
            <Card className="py-12 text-center">
              <CardContent className="space-y-2 pt-0">
                <h1 className="text-lg font-semibold text-white">Page not found</h1>
                <p className="text-sm text-zinc-400">
                  The requested route does not exist.
                </p>
              </CardContent>
            </Card>
          </Route>
        </Switch>
      </Layout>
    </SSEProvider>
  );
}

export default App;
