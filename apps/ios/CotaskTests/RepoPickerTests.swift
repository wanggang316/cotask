import XCTest
@testable import Cotask

final class RepoPickerTests: XCTestCase {
    func testUnchangedDraftAndCurrentRowDoNotReplaceSSH() {
        let ssh = "git@github.com:org/api.git"
        XCTAssertNil(RepoGroup.change(ssh, from: ssh))
        XCTAssertNil(RepoGroup.change(RepoGroup.short(ssh), from: ssh))
        XCTAssertNil(RepoGroup.change("ORG/api", from: ssh))
        XCTAssertNil(RepoGroup.change("org/api", from: "ssh://git@github.com/org/api.git"))
        XCTAssertNil(RepoGroup.change("org/api", from: "ssh://git@github.com:22/org/api.git"))
        XCTAssertNil(RepoGroup.change("org/api", from: "ssh://git@github.com/org/api.git/"))
        XCTAssertEqual(RepoGroup.change("git@host:org/API.git", from: "git@host:org/api.git"), "git@host:org/API.git")
        XCTAssertEqual(RepoGroup.short("git@host:org/api.git"), "git@host:org/api.git")
        XCTAssertEqual(RepoGroup.change("org/web", from: ssh), "org/web")
        XCTAssertEqual(RepoGroup.change("", from: ssh), "")
        XCTAssertNil(RepoGroup.change("", from: ""))
    }

    func testRejectsIncompleteAndSearchOnlyText() {
        for value in ["org/", ":", "unknown", "/name", "a b/c", "https://", "git@host:", "ssh://host/"] {
            XCTAssertNil(RepoGroup.change(value, from: "org/api"), value)
        }
    }

    func testManualValuesKeepTheirTransportAndSuffix() {
        for value in ["org/api", "https://host:8443/org/api.git", "git@host:org/api.git", "ssh://git@host:22/team/api"] {
            XCTAssertEqual(RepoGroup.change(" \(value) ", from: ""), value)
        }
    }

    func testProjectResourceDecoding() throws {
        let json = """
        [
          {
            "id": "res-1",
            "projectId": "proj-1",
            "kind": "git_repo",
            "name": "mono",
            "repoUrl": "https://github.com/acme/mono",
            "baseBranch": "main",
            "sparsePaths": ["services/api", "libs/core"],
            "executionMode": "worktree",
            "isPrimary": true,
            "position": 0
          },
          {
            "id": "res-2",
            "projectId": "proj-1",
            "kind": "local_directory",
            "name": "laptop",
            "userId": "u1",
            "daemonId": "dmn-1",
            "localPath": "/Users/alice/dev/app",
            "executionMode": "in_place",
            "isPrimary": false,
            "position": 1
          }
        ]
        """
        let decoded = try JSONDecoder().decode([ProjectResource].self, from: Data(json.utf8))
        XCTAssertEqual(decoded.count, 2)
        XCTAssertEqual(decoded[0].kind, .gitRepo)
        XCTAssertEqual(decoded[0].sparsePaths, ["services/api", "libs/core"])
        XCTAssertTrue(decoded[0].isPrimary)
        XCTAssertEqual(decoded[1].kind, .localDirectory)
        XCTAssertEqual(decoded[1].executionMode, .inPlace)
        XCTAssertEqual(decoded[1].localPath, "/Users/alice/dev/app")
        XCTAssertEqual(decoded[1].daemonId, "dmn-1")
    }

    func testProjectPRMergePolicyAndTaskDirectAgentDecoding() throws {
        let projectJSON = """
        [
          {
            "id": "p1", "key": "ENG", "name": "Engineering", "description": "", "color": "#5566ff", "icon": "",
            "status": "active", "taskCounter": 1, "position": 0,
            "createdAt": "2027-01-01T00:00:00Z", "updatedAt": "2027-01-01T00:00:00Z"
          },
          {
            "id": "p2", "key": "OPS", "name": "Ops", "description": "", "color": "#5566ff", "icon": "",
            "status": "active", "taskCounter": 0, "prMergePolicy": "wake_owner", "position": 1,
            "createdAt": "2027-01-01T00:00:00Z", "updatedAt": "2027-01-01T00:00:00Z"
          }
        ]
        """
        let projects = try JSONDecoder().decode([Project].self, from: Data(projectJSON.utf8))
        XCTAssertNil(projects[0].prMergePolicy)
        XCTAssertEqual(projects[0].effectivePRMergePolicy, .done)
        XCTAssertEqual(projects[1].prMergePolicy, .wakeOwner)
        XCTAssertEqual(projects[1].effectivePRMergePolicy, .wakeOwner)

        let taskJSON = """
        [
          {
            "id": "t1", "number": 1, "identifier": "TSK-1", "title": "Direct",
            "status": "todo", "priority": 0, "projectId": null, "assigneeId": null,
            "assigneeAgentId": "ag-1", "closeOnMerge": false, "position": 1000
          },
          {
            "id": "t2", "number": 2, "identifier": "TSK-2", "title": "Inherited",
            "status": "todo", "priority": 0, "projectId": null, "assigneeId": null,
            "assigneeAgentId": null, "closeOnMerge": null, "position": 2000
          },
          {
            "id": "t3", "number": 3, "identifier": "TSK-3", "title": "Auto close",
            "status": "todo", "priority": 0, "projectId": null, "assigneeId": null,
            "closeOnMerge": true, "position": 3000
          }
        ]
        """
        let tasks = try JSONDecoder().decode([Task].self, from: Data(taskJSON.utf8))
        XCTAssertEqual(tasks[0].assigneeAgentId, "ag-1")
        XCTAssertEqual(tasks[0].closeOnMerge, false)
        XCTAssertNil(tasks[1].assigneeAgentId)
        XCTAssertNil(tasks[1].closeOnMerge)
        XCTAssertNil(tasks[2].assigneeAgentId)
        XCTAssertEqual(tasks[2].closeOnMerge, true)
    }

    func testAnyEncodableEncodesExplicitNullsForClears() throws {
        let fields: [String: AnyEncodable] = [
            "assigneeAgentId": AnyEncodable(String?.none),
            "closeOnMerge": AnyEncodable(Bool?.none),
        ]
        let data = try JSONEncoder().encode(fields)
        let obj = try JSONSerialization.jsonObject(with: data) as? [String: Any]
        XCTAssertNotNil(obj)
        XCTAssertTrue(obj?["assigneeAgentId"] is NSNull)
        XCTAssertTrue(obj?["closeOnMerge"] is NSNull)
    }
}
