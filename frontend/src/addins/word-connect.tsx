/// <reference types="office-js" />
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "../styles/00-fonts.css";
import "./addin.css";
import ConnectDialog from "./ConnectDialog";
import { followOfficeTheme } from "./theme";

Office.onReady(() => {
  followOfficeTheme();
  createRoot(document.getElementById("root")!).render(
    <StrictMode>
      <ConnectDialog />
    </StrictMode>,
  );
});
