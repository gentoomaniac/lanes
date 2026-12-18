import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { BrowserRouter } from "react-router";
import "./styles.css";
import "./theme/theme.css";
import { CodePromptProvider } from "./components/CodePrompt";
import { ConfirmProvider } from "./components/Confirm";
import { LightboxProvider } from "./components/Lightbox";
import { PasswordPromptProvider } from "./components/PasswordPrompt";
import { App } from "./App";
import { watchConnection } from "./online";
import { SessionProvider } from "./session";

watchConnection();

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <BrowserRouter>
      <SessionProvider>
        <ConfirmProvider>
          <LightboxProvider>
            <App />
          </LightboxProvider>
          <PasswordPromptProvider />
          <CodePromptProvider />
        </ConfirmProvider>
      </SessionProvider>
    </BrowserRouter>
  </StrictMode>,
);

// Not in development: the dev server has no sw.js, and a worker would hide changes there.
if (import.meta.env.PROD && "serviceWorker" in navigator) {
  void navigator.serviceWorker.register("/sw.js");
}
