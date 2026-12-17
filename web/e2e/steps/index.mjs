// The steps of the smoke test in the order they run. A step builds on the ones before it, which
// its `needs` name (see runner.mjs).
import * as auth from "./auth.mjs";
import * as cards from "./cards.mjs";
import * as offline from "./offline.mjs";
import * as profile from "./profile.mjs";
import * as boardSettings from "./board-settings.mjs";
import * as views from "./views.mjs";
import * as liveUpdates from "./live-updates.mjs";
import * as chat from "./chat.mjs";
import * as reactions from "./reactions.mjs";
import * as notifications from "./notifications.mjs";
import * as admin from "./admin.mjs";
import * as appearance from "./appearance.mjs";
import * as linkPreviews from "./link-previews.mjs";
import * as trelloImport from "./trello-import.mjs";
import * as cardNumbers from "./card-numbers.mjs";
import * as automation from "./automation.mjs";
import * as inbox from "./inbox.mjs";

export const steps = [
  auth.manifest,
  auth.serviceWorker,
  auth.loginProviders,
  auth.register,
  auth.logoutLoginPage,
  cards.team,
  cards.board,
  cards.listsAndCards,
  cards.dragCard,
  cards.dragEdgeScroll,
  cards.cardDetail,
  cards.cardEdit,
  cards.checklistComment,
  cards.cardActivity,
  cards.attachments,
  cards.pasteImage,
  cards.dropOnDescription,
  cards.commentFile,
  cards.cardFront,
  offline.offlineReading,
  offline.savedDataCleared,
  offline.savedBoardsLost,
  profile.avatar,
  auth.linkedAccounts,
  auth.signOutEverywhere,
  profile.themes,
  profile.boardThemes,
  cards.search,
  cards.filterByLabel,
  cards.cardLinks,
  automation.automation,
  boardSettings.boardBackgroundArchive,
  boardSettings.deleteArchivedList,
  boardSettings.archiveLaneAndPanel,
  boardSettings.activityPanel,
  boardSettings.deleteBoardConfirm,
  boardSettings.deleteThrowawayBoard,
  boardSettings.secondUser,
  views.tableAndCalendar,
  views.workspaceCards,
  cardNumbers.cardNumbers,
  inbox.inbox,
  liveUpdates.liveUpdates,
  liveUpdates.liveStreamRetry,
  chat.chat,
  chat.chatHiddenCard,
  chat.chatImage,
  chat.chatTyping,
  chat.chatHistoryRace,
  reactions.reactions,
  notifications.notifications,
  notifications.notificationsPage,
  notifications.browserNotifications,
  liveUpdates.fiveTabs,
  liveUpdates.backForwardCache,
  boardSettings.visibility,
  boardSettings.worldBoard,
  boardSettings.boardOwnership,
  boardSettings.boardLayout,
  admin.linkTypesTab,
  admin.ssoGuides,
  boardSettings.templates,
  appearance.homePage,
  appearance.recentBoards,
  admin.serverInvite,
  admin.adminCreatesUser,
  admin.adminEmail,
  admin.adminSso,
  admin.adminAuditLog,
  admin.adminOverview,
  appearance.settingsShell,
  admin.adminBoards,
  linkPreviews.linkPreviews,
  linkPreviews.linkPreviewsRemoval,
  appearance.phoneWidthLight,
  trelloImport.importPageLight,
  trelloImport.accountImportLight,
  profile.apiTokenPassword,
  admin.smtpPassword,
  profile.apiTokens,
  profile.botIcon,
  profile.settingsPages,
  appearance.darkTheme,
  trelloImport.accountImportDarkPhone,
  trelloImport.importTrelloBoard,
  appearance.phoneWidth,
  linkPreviews.linkPreviewsPhoneDark,
  linkPreviews.linkPreviewCache,
  admin.serverSettingsDark,
  offline.reconnect,
  profile.storage,
  offline.logoutOffline,
];
