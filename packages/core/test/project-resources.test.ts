import { describe, expect, it, vi } from "vitest";
import { ApiClient, projectResourceSchema } from "../src";

describe("projectResourceSchema", () => {
  it("parses git_repo and normalizes optional fields", () => {
    const parsed = projectResourceSchema.parse({
      id: "res-1",
      projectId: "proj-1",
      kind: "git_repo",
      name: "monorepo",
      repoUrl: "https://github.com/acme/mono",
      baseBranch: "main",
      sparsePaths: ["services/api", "libs/core"],
      executionMode: "worktree",
      isPrimary: true,
      position: 0,
      createdAt: "2027-01-01T00:00:00Z",
      updatedAt: "2027-01-01T00:00:00Z",
    });
    expect(parsed.userId).toBeNull();
    expect(parsed.daemonId).toBeNull();
    expect(parsed.localPath).toBe("");
    expect(parsed.sparsePaths).toEqual(["services/api", "libs/core"]);
    expect(parsed.isPrimary).toBe(true);
  });

  it("parses local_directory with in_place execution mode", () => {
    const parsed = projectResourceSchema.parse({
      id: "res-2",
      projectId: "proj-1",
      kind: "local_directory",
      name: "laptop",
      userId: "u1",
      daemonId: "dmn-1",
      localPath: "/Users/alice/dev/app",
      executionMode: "in_place",
      isPrimary: true,
      createdAt: "2027-01-01T00:00:00Z",
      updatedAt: "2027-01-01T00:00:00Z",
    });
    expect(parsed.executionMode).toBe("in_place");
    expect(parsed.repoUrl).toBe("");
    expect(parsed.sparsePaths).toEqual([]);
  });
});

describe("ApiClient.projects resource methods", () => {
  it("calls list, create, update, and delete endpoints", async () => {
    const calls: { method: string; url: string; body?: string }[] = [];
    const sample = {
      id: "res-1",
      projectId: "p1",
      kind: "git_repo",
      name: "core",
      repoUrl: "https://github.com/acme/core",
      baseBranch: "main",
      sparsePaths: ["services/api"],
      executionMode: "worktree",
      isPrimary: true,
      position: 0,
      createdAt: "2027-01-01T00:00:00Z",
      updatedAt: "2027-01-01T00:00:00Z",
    };

    const mockFetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      calls.push({ method, url, body: init?.body ? String(init.body) : undefined });
      if (method === "GET") {
        return new Response(JSON.stringify([sample]), { status: 200 });
      }
      if (method === "POST") {
        return new Response(JSON.stringify(sample), { status: 201 });
      }
      if (method === "PATCH") {
        return new Response(JSON.stringify({ ...sample, name: "core-v2" }), { status: 200 });
      }
      return new Response(null, { status: 204 });
    });

    const client = new ApiClient({
      baseUrl: "http://localhost:8080/api",
      getToken: () => "tok",
      fetch: mockFetch as unknown as typeof fetch,
    });

    const listed = await client.projects.resources("p1");
    expect(listed).toHaveLength(1);

    const created = await client.projects.createResource("p1", {
      kind: "git_repo",
      name: "core",
      repoUrl: "acme/core",
      sparsePaths: ["services/api"],
      isPrimary: true,
    });
    expect(created.id).toBe("res-1");

    const updated = await client.projects.updateResource("p1", "res-1", { name: "core-v2" });
    expect(updated.name).toBe("core-v2");

    await client.projects.deleteResource("p1", "res-1");

    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual([
      "GET http://localhost:8080/api/projects/p1/resources",
      "POST http://localhost:8080/api/projects/p1/resources",
      "PATCH http://localhost:8080/api/projects/p1/resources/res-1",
      "DELETE http://localhost:8080/api/projects/p1/resources/res-1",
    ]);
  });
});
