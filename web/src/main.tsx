import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { BrowserRouter, Routes, Route, Navigate } from "react-router-dom";
import { QueryClientProvider } from "@tanstack/react-query";
import { Progress, ProgressProvider, useAnchorProgress } from "@bprogress/react";
import { queryClient } from "./lib/query-client";
import "./index.css";
import { HomePage } from "./pages/home";
import { LoginPage } from "./pages/login";
import { Layout } from "./components/layout";
import { DashboardOverviewPage } from "./pages/dashboard-overview";
import { BotsPage } from "./pages/bots";
import { BotDetailPage } from "./pages/bot-detail";
import { SendJobsPage } from "./pages/send-jobs";
import { SkillsPage } from "./pages/skills";
import { AutomationPage } from "./pages/automation";
import { CustomersPage } from "./pages/customers";
import { AIControlPage } from "./pages/ai-control";
import { SettingsPage } from "./pages/settings";
import { AdminUsersPage } from "./pages/admin-users";
import { ThemeProvider } from "./lib/theme";
import { PushProvider } from "./lib/ws";
import { TooltipProvider } from "./components/ui/tooltip";
import { Toaster } from "./components/ui/toaster";

function RouterProgress() {
  useAnchorProgress({ startOnLoad: false });
  return null;
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <PushProvider>
        <ThemeProvider>
          <TooltipProvider>
            <ProgressProvider color="oklch(0.693 0.195 151.5)">
              <BrowserRouter>
                <RouterProgress />
                <Progress />
                <Routes>
                  {/* Public Entry */}
                  <Route path="/" element={<HomePage />} />
                  <Route path="/login" element={<LoginPage />} />

                  {/* Main webot v2 Skill Hub Console */}
                  <Route path="/dashboard" element={<Layout />}>
                    <Route index element={<Navigate to="overview" replace />} />

                    {/* 1. 概览 */}
                    <Route path="overview" element={<DashboardOverviewPage />} />

                    {/* 2. 账号管理 */}
                    <Route path="accounts" element={<BotsPage />} />
                    <Route path="accounts/:id" element={<BotDetailPage />} />
                    <Route path="accounts/:id/send-jobs" element={<SendJobsPage />} />
                    <Route path="accounts/:id/ai-control" element={<AIControlPage />} />

                    {/* 3. 技能菜单 */}
                    <Route path="skills" element={<SkillsPage />} />
                    <Route path="automation" element={<AutomationPage />} />

                    {/* 4. 会员与卡密 */}
                    <Route path="customers" element={<CustomersPage />} />

                    {/* 5. AI 控制 */}
                    <Route path="ai-control" element={<AIControlPage />} />

                    {/* 6. 系统设置 & 用户管理 */}
                    <Route path="admin/users" element={<AdminUsersPage />} />
                    <Route path="settings" element={<SettingsPage />}>
                      <Route index element={<Navigate to="profile" replace />} />
                      <Route path="profile" element={null} />
                      <Route path="security" element={null} />
                      <Route path="ai" element={null} />
                    </Route>

                    <Route path="*" element={<Navigate to="/dashboard/overview" replace />} />
                  </Route>
                </Routes>
              </BrowserRouter>
              <Toaster />
            </ProgressProvider>
          </TooltipProvider>
        </ThemeProvider>
      </PushProvider>
    </QueryClientProvider>
  </StrictMode>,
);
