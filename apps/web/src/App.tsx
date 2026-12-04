import { Navigate, Route, Routes, useLocation, useMatch } from "react-router-dom";
import { useAuth } from "@/auth/AuthContext";
import { AuthPage } from "@/pages/AuthPage";
import { AppShell } from "@/components/AppShell";
import { IssuesPage } from "@/pages/IssuesPage";
import { InboxPage } from "@/pages/InboxPage";
import { ChatPage } from "@/pages/ChatPage";
import { SchedulesPage } from "@/pages/SchedulesPage";
import { SettingsModal } from "@/components/settings/SettingsModal";
import type { SettingsLocationState } from "@/components/settings/SettingsSection";
import { WorkflowPage } from "@/pages/WorkflowPage";
import { ChannelPage } from "@/pages/ChannelPage";
import { CreateTeamPage } from "@/pages/CreateTeamPage";
import { JoinPage } from "@/pages/JoinPage";
import { PRIVACY_PATH, PrivacyPage } from "@/pages/PrivacyPage";
import { NEW_TEAM_PATH, TeamRedirect, TeamScope, useTeamPath } from "@/team/TeamScope";

export function App() {
  const { user, loading } = useAuth();
  const joinMatch = useMatch("/join/:code");
  const privacyMatch = useMatch(PRIVACY_PATH);

  // The privacy policy is public and needs no data of the server.
  if (privacyMatch) {
    return <PrivacyPage />;
  }

  if (loading) {
    return (
      <div className="atmosphere flex h-dvh items-center justify-center gap-2 text-[13px] text-[var(--color-faint)]">
        <span className="h-3.5 w-3.5 animate-spin rounded-full border-[1.5px] border-[var(--color-border)] border-t-[var(--color-accent)]" />
        Loading…
      </div>
    );
  }

  // The page of a join link is the same for a visitor and a user, so that it
  // keeps its state when the visitor signs in on it.
  if (joinMatch?.params.code) {
    return <JoinPage code={joinMatch.params.code} />;
  }

  if (!user) {
    return <AuthPage />;
  }

  return (
    <Routes>
      <Route path={NEW_TEAM_PATH} element={<CreateTeamPage />} />
      <Route
        path="/t/:teamSlug/*"
        element={
          <TeamScope>
            <TeamRoutes />
          </TeamScope>
        }
      />
      {/* A URL without a team goes to the same page in a team. */}
      <Route path="*" element={<TeamRedirect />} />
    </Routes>
  );
}

/** The pages of a team, under /t/<slug>. */
function TeamRoutes() {
  const location = useLocation();
  const path = useTeamPath();
  // Settings is a dialog over the page that opened it, or over the issues
  // when the URL is opened on its own.
  const onSettings = location.pathname === path("/settings");
  const background = (location.state as SettingsLocationState | null)?.background;
  const behind =
    background && background.pathname.startsWith(path()) && background.pathname !== path("/settings")
      ? background
      : { ...location, pathname: path(), search: "", hash: "" };
  return (
    <>
    <Routes location={onSettings ? behind : location}>
      <Route element={<AppShell />}>
        <Route index element={<IssuesPage />} />
        <Route path="inbox" element={<InboxPage />} />
        {/* Agents and Skills are sections of Settings. */}
        <Route path="agents" element={<ToSettings tab="agents" />} />
        <Route path="skills" element={<ToSettings tab="skills" />} />
        <Route path="schedules" element={<SchedulesPage />} />
        <Route path="chat" element={<ChatPage />} />
        <Route path="chat/:sessionId" element={<ChatPage />} />
        <Route path="projects/:projectId/workflow" element={<WorkflowPage />} />
        <Route path="projects/:projectId" element={<ChannelPage />} />
        <Route path="projects/:projectId/bot" element={<ChannelPage />} />
        <Route path="*" element={<TeamHome />} />
      </Route>
    </Routes>
    {onSettings && <SettingsModal />}
    </>
  );
}

/** An old page that is now a section of Settings. */
function ToSettings({ tab }: { tab: string }) {
  const path = useTeamPath();
  return <Navigate to={path(`/settings?tab=${tab}`)} replace />;
}

/** An unknown page of a team shows the issues of the team. */
function TeamHome() {
  const path = useTeamPath();
  return <Navigate to={path()} replace />;
}
