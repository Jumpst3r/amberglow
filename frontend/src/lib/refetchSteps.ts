/** Progress of a metadata refetch, as RefetchMetadataModal shows it. */

export type StepStatus = "pending" | "querying" | "ok" | "empty" | "error" | "skipped";

export interface MetadataStep {
  key: string;
  group: string;
  label: string;
  source: string;
  status: StepStatus;
  detail: string;
  count: number;
}

type State = {
  steps: MetadataStep[];
  phase: "running" | "done" | "error";
  message: string;
};

type Action =
  | { type: "plan"; steps: MetadataStep[] }
  | { type: "step"; step: Pick<MetadataStep, "key" | "status" | "detail" | "count"> }
  | { type: "done"; message: string }
  | { type: "error"; message: string };

export function refetchReducer(state: State, action: Action): State {
  switch (action.type) {
    case "plan":
      return { ...state, steps: action.steps };
    case "step":
      return {
        ...state,
        steps: state.steps.map((s) =>
          // Only what changed: an update leaves the row's names empty.
          s.key === action.step.key
            ? { ...s, status: action.step.status, detail: action.step.detail, count: action.step.count }
            : s
        ),
      };
    case "done":
      return { ...state, phase: "done", message: action.message };
    case "error":
      return { ...state, phase: "error", message: action.message };
    default:
      return state;
  }
}
