import { Component, type ErrorInfo, type ReactNode } from "react";
import { recentServerErrorRef, reportClientError } from "../lib/errorReporting";

interface Props {
  children: ReactNode;
  /** Short name of the area, used in the fallback ("This panel couldn't load"). */
  label?: string;
  /** Inline (a panel inside a page) or page (the whole route). */
  variant?: "inline" | "page";
  /** Changing this value clears a caught error, e.g. the open document id. */
  resetKey?: unknown;
  onClose?: () => void;
}

interface State {
  error: Error | null;
  /** X-Request-ID of an API failure just before the crash, shown as a reference. */
  reference: string | null;
}

/**
 * Contains a render error to the area that threw it. Without one, a single
 * unexpected API shape in a side panel unmounts the whole React tree and the
 * reader is left looking at a blank page with no way back.
 */
export default class ErrorBoundary extends Component<Props, State> {
  state: State = { error: null, reference: null };

  static getDerivedStateFromError(error: Error): Partial<State> {
    return { error, reference: recentServerErrorRef()?.requestId ?? null };
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error(`[${this.props.label ?? "ui"}] render error`, error, info.componentStack);
    reportClientError("render", error, {
      componentStack: info.componentStack ?? undefined,
      boundary: this.props.label ?? "ui",
    });
  }

  componentDidUpdate(prev: Props) {
    if (this.state.error && prev.resetKey !== this.props.resetKey) {
      this.setState({ error: null, reference: null });
    }
  }

  render() {
    if (!this.state.error) return this.props.children;
    const { label = "This view", variant = "inline", onClose } = this.props;
    return (
      <div className={`error-boundary error-boundary--${variant}`} role="alert">
        <p className="error-boundary__title">{label} couldn't be displayed.</p>
        <p className="error-boundary__body">Something unexpected came back from the server. Your library is safe.</p>
        {this.state.reference && (
          <p className="error-boundary__ref">
            Reference: <code>{this.state.reference}</code>
          </p>
        )}
        <div className="error-boundary__actions">
          <button type="button" className="error-boundary__btn" onClick={() => this.setState({ error: null, reference: null })}>
            Try again
          </button>
          {onClose && (
            <button type="button" className="error-boundary__btn error-boundary__btn--quiet" onClick={onClose}>
              Close
            </button>
          )}
          {variant === "page" && (
            <button type="button" className="error-boundary__btn error-boundary__btn--quiet" onClick={() => window.location.reload()}>
              Reload page
            </button>
          )}
        </div>
      </div>
    );
  }
}
