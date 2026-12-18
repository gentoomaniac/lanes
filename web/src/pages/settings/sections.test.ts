// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import type { Team } from "../../types.ts";
import { adminSections, boardSettingsPath, currentSettingsItem, settingsSections, teamPath } from "./sections.ts";

const team = { id: "t1", name: "Design" } as Team;

test("every team gets its own group after the personal pages", () => {
  const sections = settingsSections([team], false);
  assert.deepEqual(
    sections.map((section) => section.title),
    ["Personal settings", "Design"],
  );
  assert.deepEqual(
    sections[1].items.map((item) => item.path),
    ["/settings/teams/t1/boards", "/settings/teams/t1/members", "/settings/teams/t1/settings"],
  );
});

test("the notifications page is one of the personal pages", () => {
  const sections = settingsSections([], false);
  assert.equal(currentSettingsItem(sections, "/settings/notifications")?.label, "Notifications");
});

test("only instance admins get the link to the server settings", () => {
  assert.equal(settingsSections([], false).some((section) => section.id === "admin"), false);
  const admin = settingsSections([], true).at(-1);
  assert.deepEqual(admin?.items, [{ path: "/admin", label: "Server settings" }]);
});

test("the server settings have one sidebar item per page, each its own address", () => {
  const [group] = adminSections();
  assert.equal(group.items[0].path, "/admin/overview");
  assert.equal(currentSettingsItem([group], "/admin/sso")?.label, "Single sign-on");
});

test("the current item is found by the address, with its group", () => {
  const sections = settingsSections([team], false);
  assert.deepEqual(currentSettingsItem(sections, teamPath("t1", "members")), { path: "/settings/teams/t1/members", label: "Members", section: "Design" });
  assert.equal(currentSettingsItem(sections, "/settings/profile")?.label, "Profile");
  assert.equal(currentSettingsItem(sections, "/settings/nowhere"), undefined);
});

test("the board settings addresses live under the board", () => {
  assert.equal(boardSettingsPath("b1"), "/b/b1/settings");
  assert.equal(boardSettingsPath("b1", "people"), "/b/b1/settings/people");
});

test("the security and storage pages are personal pages right after the profile", () => {
  const [personal] = settingsSections([], false);
  assert.deepEqual(
    personal.items.slice(0, 3).map((item) => item.label),
    ["Profile", "Security", "Storage"],
  );
  assert.equal(currentSettingsItem([personal], "/settings/storage")?.label, "Storage");
});
