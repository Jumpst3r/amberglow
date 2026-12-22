import { createContext, useContext } from "react";

/** The offer to say which field and venues to rank for, while it stands. */
export interface ProfileNudge {
  onAdd: () => void;
  onDismiss: () => void;
}

/** Null when there is nothing to offer: the profile is filled in, the offer
 *  was dismissed, or the library is empty. */
export const ProfileNudgeContext = createContext<ProfileNudge | null>(null);

export const useProfileNudge = () => useContext(ProfileNudgeContext);
