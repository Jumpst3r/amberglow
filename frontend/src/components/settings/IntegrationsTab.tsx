import AutoFileSection from "./AutoFileSection";

/**
 * How new papers are filed. The metadata services papers are looked up in
 * are under Data & privacy, with everything else that leaves the account.
 */
export default function IntegrationsTab() {
  return (
    <div className="settings-stack">
      <AutoFileSection />
    </div>
  );
}
