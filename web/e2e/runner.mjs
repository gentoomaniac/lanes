// Runs the steps of the smoke test. A step is one named part of the walk-through (see steps/). It
// builds on what the steps before it left behind: the logged-in user, the page it stands on, and
// the values it hands on through the context (`ctx`). `needs` names the steps whose leftovers
// this one uses, so that a run of only some steps can run those first.
import { logStep } from "./lib.mjs";

/**
 * `expects` lists the console errors (patterns) that the step provokes on purpose and that are no
 * problem while it runs, like the 401 that a logged-out page gets from GET /api/me; a block of a
 * step can say so for itself with `ctx.expectErrorsDuring`.
 */
export function defineStep(id, name, needs, run, { expects = [] } = {}) {
  return { id, name, needs, run, expects };
}

/** Checks that the steps have unique ids and only need steps that run before them. */
function checkSteps(steps) {
  const seen = new Set();
  for (const step of steps) {
    if (seen.has(step.id)) throw new Error(`two steps are called "${step.id}"`);
    for (const need of step.needs) {
      if (!seen.has(need)) throw new Error(`step "${step.id}" needs "${need}", which does not run before it`);
    }
    seen.add(step.id);
  }
}

/**
 * The steps to run for a filter: for each of the comma separated words the step with exactly that
 * id, or else every step whose id contains it, and the steps these need, in their normal order.
 * Without a filter, all steps. `isSetup` marks the steps that only run because another one needs
 * them.
 */
export function selectSteps(steps, filter) {
  checkSteps(steps);
  if (!filter) return steps.map((step) => ({ step, isSetup: false }));
  const words = filter.split(",").map((word) => word.trim()).filter(Boolean);
  const matched = steps.filter((step) => words.some((word) => (steps.some((other) => other.id === word) ? step.id === word : step.id.includes(word))));
  if (!matched.length) throw new Error(`no step id contains ${words.map((word) => `"${word}"`).join(" or ")}; the ids: ${steps.map((step) => step.id).join(", ")}`);
  const byId = new Map(steps.map((step) => [step.id, step]));
  const wanted = new Set();
  const add = (step) => {
    if (wanted.has(step)) return;
    wanted.add(step);
    step.needs.forEach((need) => add(byId.get(need)));
  };
  matched.forEach(add);
  return steps.filter((step) => wanted.has(step)).map((step) => ({ step, isSetup: !matched.includes(step) }));
}

/**
 * Runs the steps one after the other; the first failure ends the run, as the steps after it build
 * on it. What goes wrong while a step runs is reported with the id of the step.
 */
export async function runSteps(ctx, selected) {
  for (const { step, isSetup } of selected) {
    logStep(isSetup ? `${step.name} (needed by a selected step)` : step.name);
    const firstProblem = ctx.problems.length;
    const stopExpecting = step.expects.map((pattern) => ctx.expectErrors(pattern));
    try {
      await step.run(ctx);
    } catch (error) {
      ctx.problems.push(`script: ${error.stack}`);
      await ctx.shot("99-failure").catch(() => {});
      return;
    } finally {
      stopExpecting.forEach((stop) => stop());
      for (let i = firstProblem; i < ctx.problems.length; i++) ctx.problems[i] = `[${step.id}] ${ctx.problems[i]}`;
    }
  }
}
