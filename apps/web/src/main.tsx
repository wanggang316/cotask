import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { QueryClientProvider } from "@tanstack/react-query";
import { BrowserRouter } from "react-router-dom";
import { rootQueryClient } from "./lib/queryClient";
import { App } from "./App";
import { AuthProvider } from "./auth/AuthContext";
// Self-hosted variable fonts: editorial serif (identity), humanist grotesque
// (UI), and a mono for identifiers — no external CDN dependency.
import "@fontsource-variable/fraunces/opsz.css";
import "@fontsource-variable/hanken-grotesk/index.css";
import "@fontsource-variable/jetbrains-mono/index.css";
import "./index.css";

const root = document.getElementById("root");
if (!root) throw new Error("Missing #root element");

createRoot(root).render(
  <StrictMode>
    <QueryClientProvider client={rootQueryClient}>
      <BrowserRouter>
        <AuthProvider>
          <App />
        </AuthProvider>
      </BrowserRouter>
    </QueryClientProvider>
  </StrictMode>,
);
