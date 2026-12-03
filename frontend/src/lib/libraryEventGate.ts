import type { CitationJobState } from "./userEvents";

/**
 * Decides what a "library" event should do while the citation-count job may
 * be running. That job updates every paper in turn, so each update arrives
 * as an event and each check would find the list moved and download all of
 * it. While it runs, events are held back; when it ends, one check covers
 * them (and anything else that changed meanwhile).
 */
export class LibraryEventGate {
  private busy = false;
  private held = false;
  private readonly check: () => void;
  private readonly soon: () => void;

  /** `check` re-reads now; `soon` is the throttled re-read for live events. */
  constructor(check: () => void, soon: () => void) {
    this.check = check;
    this.soon = soon;
  }

  /** A "library" event arrived. */
  onLibrary(): void {
    if (this.busy) this.held = true;
    else this.soon();
  }

  /** The citation-count job's state, from a snapshot or a job event. */
  onCitation(c: CitationJobState | undefined): void {
    if (!c) return;
    const busy = c.status === "running" || c.status === "queued";
    if (this.busy && !busy && this.held) this.check();
    if (!busy) this.held = false;
    this.busy = busy;
  }
}
