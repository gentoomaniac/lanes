// Runs before the first paint: puts the colour theme and the light or dark mode of the last visit
// on <html>, so the page does not flash in the default look. The app replaces it as soon as it
// knows the user (web/src/theme/engine.ts writes the stored copy). A script file instead of an
// inline one, so that a content security policy can stay strict.
(function () {
  try {
    var paint = JSON.parse(localStorage.getItem("lanes.paint") || "null");
    if (!paint) return;
    var isDark = paint.mode === "dark" || (paint.mode !== "light" && window.matchMedia("(prefers-color-scheme: dark)").matches);
    var root = document.documentElement;
    root.dataset.theme = isDark ? "dark" : "light";
    var variables = isDark ? paint.dark : paint.light;
    for (var name in variables) {
      // The copy is only ever written by the app, but it is still checked like input.
      if (/^--[a-z-]+$/.test(name) && /^(#[0-9a-f]{6}|rgba\([0-9., ]+\))$/.test(variables[name])) root.style.setProperty(name, variables[name]);
    }
  } catch (error) {
    // No stored copy, or no localStorage: the default look is right.
  }
})();
