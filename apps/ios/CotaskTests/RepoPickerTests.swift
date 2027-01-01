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
}
