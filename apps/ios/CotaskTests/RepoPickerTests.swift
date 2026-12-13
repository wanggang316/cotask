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
}
