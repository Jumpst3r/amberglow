/// <reference types="office-js" />
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "../styles/00-fonts.css";
import "@fontsource-variable/source-serif-4/opsz.css";
import "./addin.css";
import CitePane from "./CitePane";
import { wordHost } from "./hosts/word";
import { followOfficeTheme } from "./theme";

Office.onReady((info) => {
  const root = createRoot(document.getElementById("root")!);
  if (info.host !== Office.HostType.Word) {
    root.render(<p className="pane pane--center muted">This page is the Amberglow add-in for Microsoft Word. Open it from Word: Home → Add-ins.</p>);
    return;
  }
  followOfficeTheme();
  root.render(
    <StrictMode>
      <CitePane host={wordHost} />
    </StrictMode>,
  );
});
