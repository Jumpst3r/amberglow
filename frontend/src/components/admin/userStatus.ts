import type { Tone } from "./ui";

export const STATUS_TONE: Record<string, Tone> = {
  approved: "good",
  pending: "warn",
  rejected: "bad",
  suspended: "bad",
};

export const STATUS_LABEL: Record<string, string> = {
  approved: "Approved",
  pending: "Pending",
  rejected: "Denied",
  suspended: "Suspended",
};

export const SOURCE_LABEL: Record<string, string> = {
  queue: "Approval queue",
  invite: "Invite link",
  share: "Shared collection",
  admin: "Admin",
  open: "Open sign-up",
};
