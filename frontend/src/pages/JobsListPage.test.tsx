import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { JobsListPage } from "./JobsListPage";
import { listJobs, listProjects, runJob } from "../api";

const navigateMock = vi.fn();

vi.mock("react-router-dom", async () => {
  const actual =
    await vi.importActual<typeof import("react-router-dom")>(
      "react-router-dom",
    );
  return {
    ...actual,
    useNavigate: () => navigateMock,
  };
});

vi.mock("../api", () => ({
  listJobs: vi.fn(),
  listProjects: vi.fn(),
  runJob: vi.fn(),
}));

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  });

  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter>
        <JobsListPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("JobsListPage", () => {
  const mockedListJobs = vi.mocked(listJobs);
  const mockedListProjects = vi.mocked(listProjects);
  const mockedRunJob = vi.mocked(runJob);

  beforeEach(() => {
    vi.clearAllMocks();

    mockedListProjects.mockResolvedValue([
      {
        id: "project-1",
        name: "Platform",
        slug: "platform",
        description: "Core platform pipelines",
        created_at: "2026-03-30T00:00:00Z",
        updated_at: "2026-03-30T00:00:00Z",
      },
    ]);

    mockedListJobs.mockResolvedValue([
      {
        id: "job-1",
        project_id: "project-1",
        name: "backend-ci",
        priority: 5,
        repository_url: "https://github.com/example/backend.git",
        default_ref: "main",
        push_enabled: true,
        pull_request_enabled: false,
        push_branch: "main",
        pipeline_yaml:
          "version: 1\nsteps:\n  - name: test\n    run: go test ./...\n",
        latest_build: {
          id: "build-9",
          build_number: 9,
          status: "failed",
          created_at: "2026-03-30T01:00:00Z",
          finished_at: "2026-03-30T01:02:00Z",
          error_message: "tests failed",
        },
        enabled: true,
        created_at: "2026-03-30T00:00:00Z",
        updated_at: "2026-03-30T00:00:00Z",
      },
    ]);

    mockedRunJob.mockResolvedValue({
      id: "build-123",
      attempt_number: 1,
      project_id: "project-1",
      priority: 5,
      status: "queued",
      created_at: "2026-03-30T00:00:00Z",
      queued_at: "2026-03-30T00:00:01Z",
      started_at: null,
      finished_at: null,
      current_step_index: 0,
      error_message: null,
      application_version: null,
    });
  });

  it("renders fetched jobs", async () => {
    renderPage();

    await waitFor(() => {
      expect(screen.getByText("backend-ci")).toBeTruthy();
      expect(screen.getByRole("list", { name: "Jobs" })).toBeVisible();
      const summary = screen.getByLabelText("Details for backend-ci");
      fireEvent.click(summary);
      expect(summary.parentElement).toHaveAttribute("open");
      expect(screen.getByRole("link", { name: "Platform" })).toHaveAttribute(
        "href",
        "/projects/project-1",
      );
      expect(
        screen.getByText("https://github.com/example/backend.git"),
      ).toBeTruthy();
      expect(screen.getByText("main")).toBeTruthy();
      expect(screen.getAllByText("Enabled").length).toBeGreaterThan(0);
      expect(screen.getByText("On main")).toBeTruthy();
      expect(screen.getByText("Failed")).toBeTruthy();
      expect(screen.getByRole("link", { name: "Failed" })).toHaveAttribute(
        "href",
        "/builds/build-9",
      );
      expect(screen.getByText(/#9/)).toBeTruthy();
    });
  });

  it.each([
    { pushEnabled: true, trigger: "Any branch" },
    { pushEnabled: false, trigger: "Off" },
  ])(
    "shows $trigger for a job without a push branch or build history",
    async ({ pushEnabled, trigger }) => {
      mockedListJobs.mockResolvedValueOnce([
        {
          id: "job-2",
          project_id: "project-2",
          name: "release-ci",
          enabled: false,
          priority: 5,
          repository_url: "https://example.com/release.git",
          default_ref: "main",
          push_enabled: pushEnabled,
          pull_request_enabled: false,
          pipeline_yaml: "steps: []",
          created_at: "2026-03-30T00:00:00Z",
          updated_at: "2026-03-30T00:00:00Z",
        },
      ]);

      renderPage();
      expect(
        await screen.findByRole("link", { name: "project-2" }),
      ).toHaveAttribute("href", "/projects/project-2");
      expect(screen.getByText("No builds yet")).toBeVisible();
      fireEvent.click(screen.getByLabelText("Details for release-ci"));
      expect(screen.getByText("Disabled")).toBeVisible();
      expect(screen.getByText(trigger)).toBeVisible();
    },
  );

  it("runs job and navigates to created build", async () => {
    renderPage();

    await screen.findByText("backend-ci");
    fireEvent.click(
      screen.getByRole("button", { name: "Run Now: backend-ci" }),
    );

    await waitFor(() => {
      expect(mockedRunJob).toHaveBeenCalledWith("job-1");
      expect(navigateMock).toHaveBeenCalledWith("/builds/build-123");
    });
  });

  it("shows run-now error message", async () => {
    mockedRunJob.mockRejectedValueOnce(new Error("API 409: job is disabled"));

    renderPage();

    await screen.findByText("backend-ci");
    fireEvent.click(
      screen.getByRole("button", { name: "Run Now: backend-ci" }),
    );

    await waitFor(() => {
      expect(screen.getByText(/Failed to run job/)).toBeTruthy();
      expect(screen.getByText(/job is disabled/)).toBeTruthy();
    });
  });
});
