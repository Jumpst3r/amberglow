// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import WorkDetails from "./WorkDetails";
import type { UserDocument } from "../../types/library";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

function mount(doc: Partial<UserDocument>, canEdit = true) {
  const onSave = vi.fn(async () => null);
  const onConfirm = vi.fn(async () => null);
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root!.render(<WorkDetails doc={{ item_type: "report", ...doc } as UserDocument} canEdit={canEdit} onSave={onSave} onConfirm={onConfirm} />));
  const row = (label: string) => [...host!.querySelectorAll(".web-details__row")].find((r) => r.querySelector("dt")?.textContent === label) as HTMLElement;
  return { onConfirm, row };
}

describe("WorkDetails sources", () => {
  it("asks the owner to check a value read off the PDF, and keeps it on one click", async () => {
    const { onConfirm, row } = mount({
      publisher: "Acme Labs", number: "TR-7", work_fields: { genre: "Datasheet" },
      field_sources: { publisher: "pdf", number: "crossref", genre: "user" },
    });
    const institution = row("Institution");
    expect(institution.textContent).toContain("Read from the PDF");
    const keep = [...institution.querySelectorAll("button")].find((b) => b.textContent === "Looks right")!;
    expect(keep).toBeTruthy();
    await act(async () => { keep.click(); });
    expect(onConfirm).toHaveBeenCalledWith({ column: "publisher" });

    const number = row("Report number");
    expect(number.textContent).toContain("From Crossref");
    expect([...number.querySelectorAll("button")].some((b) => b.textContent === "Looks right")).toBe(false);

    const genre = row("Report type");
    expect(genre.querySelector(".web-details__note")).toBeNull();
  });

  it("offers nothing to check to a reader who cannot edit, nor for an empty field", () => {
    const { row } = mount({ publisher: "Acme Labs", field_sources: { publisher: "pdf", number: "pdf" } }, false);
    expect([...row("Institution").querySelectorAll("button")].some((b) => b.textContent === "Looks right")).toBe(false);
    expect(row("Report number").querySelector(".web-details__note")).toBeNull();
  });
});
