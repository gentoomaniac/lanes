import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { BrowserRouter } from "react-router";
import "./styles.css";
import { ConfirmProvider } from "./components/Confirm";
import { PasswordPromptProvider } from "./components/PasswordPrompt";
import { App } from "./App";
import { SessionProvider } from "./session";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <BrowserRouter>
      <SessionProvider>
        <ConfirmProvider>
          <App />
          <PasswordPromptProvider />
        </ConfirmProvider>
      </SessionProvider>
    </BrowserRouter>
  </StrictMode>,
);
