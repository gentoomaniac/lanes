/** Notifications and Web Locks exist only on pages served over HTTPS or from localhost. */
export function canShowNotifications(): boolean {
  return window.isSecureContext && "Notification" in window && "locks" in navigator;
}

/** Tells the other tabs that the settings changed, so that the leading tab uses the new ones. */
export const SETTINGS_CHANNEL = "lanes-notification-settings";
