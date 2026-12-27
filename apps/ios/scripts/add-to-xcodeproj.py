#!/usr/bin/env python3
"""Adds Swift files to Cotask.xcodeproj without XcodeGen, for a machine
without macOS. Each argument is a path under apps/ios/Cotask whose folder is
already a group of the project, such as Views/RoomView.swift. On a Mac,
`xcodegen generate` gives the same result. A file already in the project is
skipped."""
import hashlib
import os
import re
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
PBX = os.path.join(ROOT, "Cotask.xcodeproj", "project.pbxproj")


def ident(seed: str) -> str:
    return hashlib.sha1(seed.encode()).hexdigest()[:24].upper()


def main(paths):
    s = open(PBX).read()
    for rel in paths:
        folder, name = os.path.split(rel)
        group = os.path.basename(folder)
        if f"/* {name} */ = {{isa = PBXFileReference" in s:
            print(f"skip {rel}: already in the project")
            continue
        ref, build = ident("ref:" + rel), ident("build:" + rel)
        s = s.replace(
            "/* End PBXBuildFile section */",
            f"\t\t{build} /* {name} in Sources */ = {{isa = PBXBuildFile; fileRef = {ref} /* {name} */; }};\n"
            "/* End PBXBuildFile section */",
        )
        s = s.replace(
            "/* End PBXFileReference section */",
            f"\t\t{ref} /* {name} */ = {{isa = PBXFileReference; lastKnownFileType = sourcecode.swift; "
            f"path = {name}; sourceTree = \"<group>\"; }};\n"
            "/* End PBXFileReference section */",
        )
        m = re.search(r"\t\t[0-9A-F]{24} /\* " + re.escape(group) + r" \*/ = \{\n\t\t\tisa = PBXGroup;\n\t\t\tchildren = \(\n", s)
        if not m:
            sys.exit(f"no group {group} for {rel}")
        s = s[: m.end()] + f"\t\t\t\t{ref} /* {name} */,\n" + s[m.end():]
        # The app target's phase, the one that builds AppStore.swift: the
        # phase of the tests can come first in the file.
        phases = list(re.finditer(r"isa = PBXSourcesBuildPhase;\n\t\t\tbuildActionMask = \d+;\n\t\t\tfiles = \(\n", s))
        m = next((p for p in phases if "AppStore.swift in Sources" in s[p.end():s.find(");", p.end())]), None)
        if not m:
            sys.exit("no sources build phase of the app")
        s = s[: m.end()] + f"\t\t\t\t{build} /* {name} in Sources */,\n" + s[m.end():]
        print(f"added {rel}")
    open(PBX, "w").write(s)


if __name__ == "__main__":
    main(sys.argv[1:])
