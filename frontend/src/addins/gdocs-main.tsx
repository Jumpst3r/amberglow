import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "../styles/00-fonts.css";
import "@fontsource-variable/source-serif-4/opsz.css";
import "./addin.css";
import CitePane from "./CitePane";
import { createGdocsHost } from "./hosts/gdocs";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <CitePane host={createGdocsHost()} />
  </StrictMode>,
);
