/**
 * The Word add-in manifest for this instance. Built in the browser from the
 * page's own origin, because the add-in is served from wherever the app is:
 * each instance gets a manifest pointing at itself.
 */

function escapeXml(s: string): string {
  return s.replace(/[<>&'"]/g, (c) => ({ "<": "&lt;", ">": "&gt;", "&": "&amp;", "'": "&apos;", '"': "&quot;" })[c]!);
}

/**
 * A stable add-in id for an origin, so downloading the manifest again updates
 * the installed add-in instead of adding a second one beside it.
 */
export async function addinIdFor(origin: string): Promise<string> {
  const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(`techno-rag-word:${origin}`)));
  const b = digest.slice(0, 16);
  b[6] = (b[6] & 0x0f) | 0x50; // name-based UUID
  b[8] = (b[8] & 0x3f) | 0x80;
  const hex = Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

/** Where the published add-in lives. Its manifest is the one in the store. */
export const PRODUCTION_ORIGIN = "https://amberglow.app";

/**
 * Production's previous origin. It still serves the app (and /addins/), so
 * add-ins installed from a manifest that points there keep loading.
 */
export const LEGACY_PRODUCTION_ORIGIN = "https://techno-rag.xyz";

/**
 * The store add-in's id: addinIdFor(LEGACY_PRODUCTION_ORIGIN), written out so
 * it can never change by accident (a test checks the two agree). It is also
 * what a manifest downloaded from the production Settings page carried, so
 * those installs are updated in place rather than duplicated. It stays the
 * same across the move to PRODUCTION_ORIGIN for that reason.
 */
export const PRODUCTION_ADDIN_ID = "7f687009-2187-513d-9746-17f60a399a32";

/**
 * The id a manifest built on this origin carries: production's own on either
 * production origin, so downloading the manifest again on the new domain
 * updates an add-in installed from the old one; otherwise addinIdFor(origin).
 */
export async function manifestIdFor(origin: string): Promise<string> {
  if (origin === PRODUCTION_ORIGIN || origin === LEGACY_PRODUCTION_ORIGIN) return PRODUCTION_ADDIN_ID;
  return addinIdFor(origin);
}

/** Bump on every manifest change; Office caches manifests by version. */
export const MANIFEST_VERSION = "1.4.0.0";

export function wordManifest(origin: string, id: string): string {
  const o = escapeXml(origin);
  const paneUrl = `${o}/addins/word/`;
  const support = `${o}/addins/word/support/`;
  const icon = (n: number) => `${o}/addins/icon-${n}.png`;
  const iconSet = (res: string) => `<bt:Image size="16" resid="${res}16"/>
                  <bt:Image size="32" resid="${res}32"/>
                  <bt:Image size="80" resid="${res}80"/>`;
  const icons = iconSet("TechnoRag.Icon");
  // One button per command, in the order a reference manager's Word tab
  // puts them, so people find each where they expect it.
  const button = (id: string, name: string, action: string) => `<Control xsi:type="Button" id="TechnoRag.${id}">
                <Label resid="TechnoRag.${name}Label"/>
                <Supertip>
                  <Title resid="TechnoRag.${name}Label"/>
                  <Description resid="TechnoRag.${name}Tip"/>
                </Supertip>
                <Icon>
                  ${iconSet(`TechnoRag.${name}Icon`)}
                </Icon>
                ${action}
              </Control>`;
  const pane = (url: string) => `<Action xsi:type="ShowTaskpane">
                  <TaskpaneId>TechnoRag.Pane</TaskpaneId>
                  <SourceLocation resid="${url}"/>
                </Action>`;
  const fn = (name: string) => `<Action xsi:type="ExecuteFunction">
                  <FunctionName>${name}</FunctionName>
                </Action>`;
  const ribbonIcon = (name: string, file: string) =>
    [16, 32, 80].map((n) => `<bt:Image id="TechnoRag.${name}Icon${n}" DefaultValue="${o}/addins/ribbon/${file}-${n}.png"/>`).join("\n        ");
  return `<?xml version="1.0" encoding="UTF-8"?>
<OfficeApp xmlns="http://schemas.microsoft.com/office/appforoffice/1.1"
           xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"
           xmlns:bt="http://schemas.microsoft.com/office/officeappbasictypes/1.0"
           xmlns:ov="http://schemas.microsoft.com/office/taskpaneappversionoverrides"
           xsi:type="TaskPaneApp">
  <Id>${id}</Id>
  <Version>${MANIFEST_VERSION}</Version>
  <ProviderName>Amberglow</ProviderName>
  <DefaultLocale>en-US</DefaultLocale>
  <DisplayName DefaultValue="Amberglow Citations"/>
  <Description DefaultValue="Cite papers from your Amberglow library in any journal’s style, with footnotes, page numbers and a bibliography that keeps itself up to date."/>
  <IconUrl DefaultValue="${icon(32)}"/>
  <HighResolutionIconUrl DefaultValue="${icon(64)}"/>
  <SupportUrl DefaultValue="${support}"/>
  <AppDomains>
    <AppDomain>${o}</AppDomain>
  </AppDomains>
  <Hosts>
    <Host Name="Document"/>
  </Hosts>
  <Requirements>
    <Sets DefaultMinVersion="1.3">
      <Set Name="WordApi" MinVersion="1.3"/>
    </Sets>
  </Requirements>
  <DefaultSettings>
    <SourceLocation DefaultValue="${paneUrl}"/>
  </DefaultSettings>
  <Permissions>ReadWriteDocument</Permissions>
  <VersionOverrides xmlns="http://schemas.microsoft.com/office/taskpaneappversionoverrides" xsi:type="VersionOverridesV1_0">
    <Hosts>
      <Host xsi:type="Document">
        <DesktopFormFactor>
          <GetStarted>
            <Title resid="TechnoRag.GetStartedTitle"/>
            <Description resid="TechnoRag.GetStartedTip"/>
            <LearnMoreUrl resid="TechnoRag.SupportUrl"/>
          </GetStarted>
          <FunctionFile resid="TechnoRag.CommandsUrl"/>
          <ExtensionPoint xsi:type="PrimaryCommandSurface">
            <CustomTab id="TechnoRag.Tab">
              <Group id="TechnoRag.Group">
                <Label resid="TechnoRag.GroupLabel"/>
                <Icon>
                  ${icons}
                </Icon>
              ${button("Cite", "Cite", pane("TechnoRag.PaneUrl"))}
              ${button("Bibliography", "Bib", fn("updateBibliography"))}
              ${button("Preferences", "Prefs", pane("TechnoRag.PrefsUrl"))}
              ${button("Refresh", "Refresh", fn("refreshCitations"))}
              </Group>
              <!-- Apart from the everyday buttons: it turns every citation
                   into plain text, so it should never be a slip away. -->
              <Group id="TechnoRag.FinalizeGroup">
                <Label resid="TechnoRag.FinalizeGroupLabel"/>
                <Icon>
                  ${iconSet("TechnoRag.UnlinkIcon")}
                </Icon>
              ${button("Unlink", "Unlink", fn("unlinkCitations"))}
              </Group>
              <Label resid="TechnoRag.TabLabel"/>
            </CustomTab>
          </ExtensionPoint>
        </DesktopFormFactor>
      </Host>
    </Hosts>
    <Resources>
      <bt:Images>
        <bt:Image id="TechnoRag.Icon16" DefaultValue="${icon(16)}"/>
        <bt:Image id="TechnoRag.Icon32" DefaultValue="${icon(32)}"/>
        <bt:Image id="TechnoRag.Icon80" DefaultValue="${icon(80)}"/>
        ${ribbonIcon("Cite", "cite")}
        ${ribbonIcon("Bib", "bibliography")}
        ${ribbonIcon("Prefs", "preferences")}
        ${ribbonIcon("Refresh", "refresh")}
        ${ribbonIcon("Unlink", "unlink")}
      </bt:Images>
      <bt:Urls>
        <bt:Url id="TechnoRag.PaneUrl" DefaultValue="${paneUrl}"/>
        <bt:Url id="TechnoRag.PrefsUrl" DefaultValue="${paneUrl}?view=preferences"/>
        <bt:Url id="TechnoRag.CommandsUrl" DefaultValue="${o}/addins/word/commands/"/>
        <bt:Url id="TechnoRag.SupportUrl" DefaultValue="${support}"/>
      </bt:Urls>
      <bt:ShortStrings>
        <bt:String id="TechnoRag.TabLabel" DefaultValue="Amberglow"/>
        <bt:String id="TechnoRag.GroupLabel" DefaultValue="Citations"/>
        <bt:String id="TechnoRag.FinalizeGroupLabel" DefaultValue="Finalize"/>
        <bt:String id="TechnoRag.CiteLabel" DefaultValue="Add/Edit Citation"/>
        <bt:String id="TechnoRag.BibLabel" DefaultValue="Add/Edit Bibliography"/>
        <bt:String id="TechnoRag.PrefsLabel" DefaultValue="Document Preferences"/>
        <bt:String id="TechnoRag.RefreshLabel" DefaultValue="Refresh"/>
        <bt:String id="TechnoRag.UnlinkLabel" DefaultValue="Unlink Citations"/>
        <bt:String id="TechnoRag.GetStartedTitle" DefaultValue="Cite from your Amberglow library"/>
      </bt:ShortStrings>
      <bt:LongStrings>
        <bt:String id="TechnoRag.CiteTip" DefaultValue="Search your library and insert a citation at the cursor. With the cursor in a citation, edit it."/>
        <bt:String id="TechnoRag.BibTip" DefaultValue="Insert the bibliography at the cursor, or bring the existing one up to date."/>
        <bt:String id="TechnoRag.PrefsTip" DefaultValue="Choose this document's citation style, its language and the bibliography heading."/>
        <bt:String id="TechnoRag.RefreshTip" DefaultValue="Renumber and update every citation and the bibliography from your library."/>
        <bt:String id="TechnoRag.UnlinkTip" DefaultValue="Turn every citation and the bibliography into plain text, for the version you submit."/>
        <bt:String id="TechnoRag.GetStartedTip" DefaultValue="Open the Amberglow tab, choose Add/Edit Citation, sign in, and search for a paper to cite it."/>
      </bt:LongStrings>
    </Resources>
  </VersionOverrides>
</OfficeApp>
`;
}
