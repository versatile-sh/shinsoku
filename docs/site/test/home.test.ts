import { expect, test } from "bun:test";
import { branches, files, journey, rerun, total } from "../app/home/rule";
import { needed, said, start, step, type Move, type Trust } from "../app/home/trust";

const names = (file: Parameters<typeof rerun>[0]) => [...rerun(file).keys()].sort();
const play = (...moves: Move[]) => moves.reduce<Trust>(step, start);

test("an edit in api runs only what reads api, as shinsoku does on the sample", () => {
  expect(names("api/api.go")).toEqual(["build-api", "test-api", "vet-api"]);
  expect(rerun("api/api.go").get("test-api")).toEqual(["need build-api changed", "api/api.go changed"]);
});

test("an edit in store runs every Go task and no web task", () => {
  expect(names("store/store.go")).toEqual(["build-api", "build-store", "test-api", "test-store", "vet-api"]);
  expect(rerun("store/store.go").get("test-store")).toEqual(["need build-store changed", "store/store.go changed"]);
});

test("an edit in the web package runs its two tasks", () => {
  expect(names("web/src/app.js")).toEqual(["lint-web", "test-web"]);
});

test("a file no key reads runs nothing", () => {
  expect(names("README.md")).toEqual([]);
  expect(total).toBe(7);
});

test("a task of the picture covers the lanes of all that follows it", () => {
  expect(Object.fromEntries(branches.map(({ name, wave, lane, lanes }) => [name, [wave, lane, lanes]]))).toEqual({
    "build-store": [0, 1, 3],
    "lint-web": [0, 4, 1],
    "build-api": [1, 1, 2],
    "test-store": [1, 3, 1],
    "test-web": [1, 4, 1],
    "test-api": [2, 1, 1],
    "vet-api": [2, 2, 1],
  });
});

test("the ball stops only at the tasks that run", () => {
  for (const file of files) {
    const held = [...journey(file, 0)].filter(([, { at, go }]) => go > at).map(([name]) => name);
    expect(held.sort()).toEqual(names(file));
  }
});

test("the ball reaches a task only after the one it needs is done", () => {
  for (const file of files) {
    const stops = journey(file, 0);
    for (const { name, needs } of branches) for (const need of needs) expect(stops.get(name)!.at).toBeGreaterThan(stops.get(need)!.go);
  }
});

test("running the same tree again never adds to the streak", () => {
  expect(play("same", "same", "same").streak).toBe(0);
  expect(play("other", "same", "same").streak).toBe(1);
});

test("a disagreement resets the streak", () => {
  expect(play("other", "other", "fail").streak).toBe(0);
});

test("a hit is served only after enough agreements", () => {
  const earned = play("other", "other", "other");
  expect(earned.streak).toBe(needed);
  expect(said(earned.log.at(-1)!)).toContain("not trusted yet (2 agreements");
  expect(said(step(earned, "other").log.at(-1)!)).toBe("hit trusted (3 agreements in a row)");
});
