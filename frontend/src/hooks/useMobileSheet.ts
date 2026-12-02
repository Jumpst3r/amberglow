import { useCallback } from "react";
import { useFocusTrap } from "./useFocusTrap";
import { useIsPhone } from "./useMediaQuery";
import { useSwipeDismiss } from "./useSwipeDismiss";

/**
 * What every dialog in the app needs to behave like a sheet on a phone: focus
 * held inside it for a keyboard, and a swipe down that throws it away for a
 * thumb.
 *
 * Both want a ref on the same element, so this hands back one callback ref to
 * attach and the phone check the caller needs anyway to decide whether to
 * draw a grab handle.
 */
export function useMobileSheet({
  onClose,
  active = true,
  trapFocus = true,
}: {
  onClose: () => void;
  active?: boolean;
  trapFocus?: boolean;
}) {
  const isPhone = useIsPhone();
  const trapRef = useFocusTrap<HTMLElement>(active && trapFocus);
  const dragRef = useSwipeDismiss<HTMLElement>({ onDismiss: onClose, enabled: active && isPhone });

  const ref = useCallback((node: HTMLElement | null) => {
    trapRef.current = node;
    dragRef.current = node;
  }, [trapRef, dragRef]);

  return { ref, isPhone };
}

export default useMobileSheet;
