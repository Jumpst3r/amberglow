/**
 * Whether the reader has pinched the page itself larger. A finger then moves
 * around the enlarged page, and the app's own swipes (a row's actions, a
 * sheet pushed away) leave it alone.
 */
export function isPageZoomed(): boolean {
  return (window.visualViewport?.scale ?? 1) > 1.02;
}
