import { act, fireEvent, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AuthContext, type AuthContextValue } from "../auth-context";
import type { ApplicationRelease } from "../types/applicationRelease";
import type { BuildStatus } from "../types/build";
import { FAST_POLL_INTERVAL } from "../utils/build";
import { BuildApplicationReleaseSection } from "./BuildApplicationReleaseSection";

const digest = `registry.example/app@sha256:${"a".repeat(64)}`;
const release: ApplicationRelease = {
  id: "release-1",
  project_id: "project-1",
  build_id: "build-1",
  application_version: "1.2.3",
  status: "pending",
  auto_channel: "latest",
  outputs: [
    {
      id: "one",
      key: "artifact:dist",
      kind: "artifact",
      name: "dist",
      status: "published",
      artifact_id: "file-1",
      immutable_reference: "1.2.3:file-1",
    },
    {
      id: "two",
      key: "image:web",
      kind: "image",
      name: "web",
      status: "published",
      target_image_reference: "app/web",
      immutable_reference: digest,
      execution_job_id: "execution-1",
    },
    {
      id: "three",
      key: "image:api",
      kind: "image",
      name: "api",
      status: "pending",
    },
  ],
};
const fetch = vi.fn<typeof globalThis.fetch>();
function respond(data: ApplicationRelease = release) {
  return Response.json({ data });
}
function deny(status: number) {
  return Response.json({ error: { message: "Unavailable" } }, { status });
}
function setup(status: BuildStatus = "success") {
  const client = new QueryClient();
  const view = (
    id = "build-1",
    userID = "user-1",
    authStatus: AuthContextValue["authStatus"] = "authenticated",
  ) => (
    <MemoryRouter>
      <QueryClientProvider client={client}>
        <AuthContext.Provider
          value={{
            currentUser: {
              id: userID,
              email: "test@example.org",
              global_role: "user",
            },
            authMode: "header",
            authStatus,
            error: null,
            isGlobalAdmin: false,
            loginAvailable: false,
            login: vi.fn(),
            logout: vi.fn(),
            refreshCurrentUser: vi.fn(),
          }}
        >
          <BuildApplicationReleaseSection build={{ id, status }} />
        </AuthContext.Provider>
      </QueryClientProvider>
    </MemoryRouter>
  );
  const result = render(view(), { reactStrictMode: true });
  return {
    client,
    context: (...args: Parameters<typeof view>) =>
      result.rerender(view(...args)),
  };
}
async function tick(ms = 1) {
  await act(() => vi.advanceTimersByTimeAsync(ms));
}
async function toggle() {
  fireEvent.click(
    screen.getByText("Application release", { selector: "summary" }),
  );
  await tick();
  await tick();
}
beforeEach(() => {
  vi.useFakeTimers();
  fetch.mockReset();
  vi.stubGlobal("fetch", fetch);
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

it("lazily renders jobless declared outputs and polls a pending release on a successful build", async () => {
  fetch.mockResolvedValueOnce(respond()).mockResolvedValueOnce(
    respond({
      ...release,
      status: "complete",
      outputs: release.outputs.slice(0, 2),
    }),
  );
  setup();
  expect(fetch).not.toHaveBeenCalled();
  await toggle();
  expect(fetch).toHaveBeenCalledTimes(1);
  for (const text of [
    "Release status",
    "release-1",
    "1.2.3",
    "pending",
    "2 of 3 published",
    digest,
    "app/web",
    "1.2.3:file-1",
    "Publication not yet recorded",
  ])
    expect(screen.getByText(text)).toBeVisible();
  expect(screen.getAllByRole("link")).toHaveLength(1);
  expect(screen.getByRole("link")).toHaveAttribute("href", "/artifacts/file-1");
  expect(
    screen.queryByText(/latest|stable|promote|deployed|execution-1/i),
  ).not.toBeInTheDocument();
  await tick(FAST_POLL_INTERVAL + 5);
  expect(screen.getByText("complete")).toBeVisible();
  await tick(FAST_POLL_INTERVAL * 2);
  expect(fetch).toHaveBeenCalledTimes(2);
});

it("recovers an early 404, stops when closed and revalidates on reopening", async () => {
  fetch
    .mockResolvedValueOnce(deny(404))
    .mockResolvedValueOnce(respond())
    .mockResolvedValueOnce(
      respond({
        ...release,
        job_id: "job-1",
        status: "failed",
        failure_reason: "Build canceled",
        outputs: [
          ...release.outputs,
          {
            id: "four",
            key: "artifact:docs",
            name: "docs",
            kind: "artifact",
            status: "failed",
            failure_reason: "Upload failed",
          },
        ],
      }),
    );
  setup("preparing");
  await toggle();
  expect(
    screen.getByText("No application release available for this build."),
  ).toBeVisible();
  await tick(FAST_POLL_INTERVAL + 5);
  expect(screen.getByText("release-1")).toBeVisible();
  await toggle();
  await tick(FAST_POLL_INTERVAL * 2);
  expect(fetch).toHaveBeenCalledTimes(2);
  await toggle();
  for (const text of [
    "Build canceled",
    "Upload failed",
    "Publication not yet recorded",
    "2 of 4 published",
  ])
    expect(screen.getByText(text)).toBeVisible();
  await tick(FAST_POLL_INTERVAL * 2);
  expect(fetch).toHaveBeenCalledTimes(3);
});

it.each([401, 403])(
  "replaces protected cached data after HTTP %s and stops polling",
  async (status) => {
    fetch.mockResolvedValueOnce(respond()).mockResolvedValueOnce(deny(status));
    const { client } = setup();
    await toggle();
    expect(screen.getByText(digest)).toBeVisible();
    await tick(FAST_POLL_INTERVAL + 5);
    expect(screen.getByRole("alert")).toHaveTextContent(
      status === 401 ? /sign in/i : /permission/i,
    );
    expect(screen.queryByText(digest)).not.toBeInTheDocument();
    expect(
      client.getQueriesData({ queryKey: ["buildApplicationRelease"] })[0][1],
    ).toBe(status);
    await tick(FAST_POLL_INTERVAL * 2);
    expect(fetch).toHaveBeenCalledTimes(2);
  },
);

it("isolates build and user changes, and never fetches while signed out", async () => {
  fetch
    .mockResolvedValueOnce(respond())
    .mockResolvedValueOnce(deny(404))
    .mockResolvedValueOnce(deny(403));
  const { context } = setup();
  await toggle();
  expect(screen.getByText(digest)).toBeVisible();
  context("build-2");
  expect(screen.queryByText(digest)).not.toBeInTheDocument();
  await tick();
  expect(
    screen.getByText("No application release available for this build."),
  ).toBeVisible();
  await tick(FAST_POLL_INTERVAL * 2);
  expect(fetch).toHaveBeenCalledTimes(2);
  context("build-2", "user-2");
  await tick();
  expect(screen.getByRole("alert")).toHaveTextContent(/permission/i);
  context("build-2", "user-2", "unauthenticated");
  expect(screen.getByRole("status")).toHaveTextContent(/sign in/i);
  expect(fetch).toHaveBeenCalledTimes(3);
});

it("offers manual retry on a transient error", async () => {
  fetch.mockResolvedValueOnce(deny(503)).mockResolvedValueOnce(respond());
  setup();
  await toggle();
  const retry = screen.getByRole("button", { name: "Retry" });
  retry.focus();
  expect(retry).toHaveFocus();
  fireEvent.click(retry);
  await tick();
  expect(screen.getByText("release-1")).toBeVisible();
});
