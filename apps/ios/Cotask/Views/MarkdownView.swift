import SwiftUI
import UIKit

// MARK: - Model

/// A block of Markdown: what the parser makes of the lines of a text.
indirect enum MarkdownBlock: Hashable {
    case heading(level: Int, text: String)
    case paragraph(String)
    case code(language: String, text: String)
    case quote([MarkdownBlock])
    case list(ordered: Bool, start: Int, items: [MarkdownListItem])
    case table(header: [String], alignments: [MarkdownColumnAlignment], rows: [[String]])
    case image(alt: String, url: String)
    case rule
}

/// One item of a list. `checked` is nil for an item that is not a task.
struct MarkdownListItem: Hashable {
    var checked: Bool?
    var blocks: [MarkdownBlock]
}

enum MarkdownColumnAlignment: Hashable {
    case leading, center, trailing

    var horizontal: HorizontalAlignment {
        switch self {
        case .leading: return .leading
        case .center: return .center
        case .trailing: return .trailing
        }
    }

    var frame: Alignment {
        switch self {
        case .leading: return .leading
        case .center: return .center
        case .trailing: return .trailing
        }
    }
}

// MARK: - Parser

/// A small parser of GitHub flavored Markdown: headings, paragraphs, fenced
/// code, quotes, nested and task lists, tables, images and rules. Inline
/// syntax (emphasis, code, links, strikethrough) is left to `MarkdownInline`.
/// Syntax it does not know stays plain text.
enum MarkdownParser {
    private static let cache: NSCache<NSString, Box> = {
        let c = NSCache<NSString, Box>()
        c.countLimit = 300
        return c
    }()

    private final class Box {
        let blocks: [MarkdownBlock]
        init(_ blocks: [MarkdownBlock]) { self.blocks = blocks }
    }

    static func parse(_ source: String) -> [MarkdownBlock] {
        let key = source as NSString
        if let hit = cache.object(forKey: key) { return hit.blocks }
        let lines = source
            .replacingOccurrences(of: "\r\n", with: "\n")
            .replacingOccurrences(of: "\t", with: "    ")
            .components(separatedBy: "\n")
        var parser = BlockParser(lines: lines)
        let blocks = parser.parse()
        cache.setObject(Box(blocks), forKey: key)
        return blocks
    }
}

private struct ListMarker {
    let indent: Int
    let ordered: Bool
    let number: Int
    /// The text after the marker.
    let content: String
}

private struct BlockParser {
    let lines: [String]
    var i = 0

    init(lines: [String]) { self.lines = lines }

    mutating func parse() -> [MarkdownBlock] {
        var out: [MarkdownBlock] = []
        while i < lines.count {
            let line = lines[i]
            let trimmed = line.trimmingCharacters(in: .whitespaces)
            if trimmed.isEmpty {
                i += 1
            } else if let fence = Self.fence(trimmed) {
                out.append(code(fence: fence, language: String(trimmed.dropFirst(fence.count)).trimmingCharacters(in: .whitespaces)))
            } else if Self.isRule(trimmed) {
                out.append(.rule)
                i += 1
            } else if let heading = Self.heading(trimmed) {
                out.append(heading)
                i += 1
            } else if trimmed.hasPrefix(">") {
                out.append(quote())
            } else if Self.listMarker(line) != nil {
                out.append(list())
            } else if isTableStart(at: i) {
                out.append(table())
            } else {
                out.append(contentsOf: paragraph())
            }
        }
        return out
    }

    // MARK: Blocks

    private mutating func code(fence: String, language: String) -> MarkdownBlock {
        let fenceIndent = Self.indent(lines[i])
        i += 1
        var body: [String] = []
        while i < lines.count {
            let line = lines[i]
            if line.trimmingCharacters(in: .whitespaces).hasPrefix(fence) {
                i += 1
                break
            }
            body.append(Self.dropIndent(line, upTo: fenceIndent))
            i += 1
        }
        return .code(language: language, text: body.joined(separator: "\n"))
    }

    private mutating func quote() -> MarkdownBlock {
        var body: [String] = []
        while i < lines.count {
            let trimmed = lines[i].trimmingCharacters(in: .whitespaces)
            guard trimmed.hasPrefix(">") else { break }
            var rest = trimmed.dropFirst()
            if rest.first == " " { rest = rest.dropFirst() }
            body.append(String(rest))
            i += 1
        }
        var inner = BlockParser(lines: body)
        return .quote(inner.parse())
    }

    private mutating func list() -> MarkdownBlock {
        guard let first = Self.listMarker(lines[i]) else { return .paragraph(lines[i]) }
        let base = first.indent
        var items: [MarkdownListItem] = []

        while i < lines.count, let marker = Self.listMarker(lines[i]),
              marker.indent <= base + 1, marker.ordered == first.ordered {
            i += 1
            var children: [String] = []
            var lastBlank = false
            while i < lines.count {
                let line = lines[i]
                let trimmed = line.trimmingCharacters(in: .whitespaces)
                if trimmed.isEmpty {
                    // A blank line ends the item, unless an indented line follows.
                    var j = i + 1
                    while j < lines.count, lines[j].trimmingCharacters(in: .whitespaces).isEmpty { j += 1 }
                    if j < lines.count, Self.indent(lines[j]) > base, Self.listMarker(lines[j]).map({ $0.indent > base + 1 }) ?? true {
                        children.append("")
                        lastBlank = true
                        i += 1
                        continue
                    }
                    break
                }
                let lead = Self.indent(line)
                if let m = Self.listMarker(line), m.indent <= base + 1 { break }
                if lead > base {
                    children.append(line)
                } else if !lastBlank && !Self.startsBlock(trimmed) {
                    // A lazy line goes on with the paragraph of the item.
                    children.append(line)
                } else {
                    break
                }
                lastBlank = false
                i += 1
            }
            let strip = children.filter { !$0.trimmingCharacters(in: .whitespaces).isEmpty }
                .map(Self.indent).min() ?? 0
            var content = marker.content
            var checked: Bool?
            if content.hasPrefix("[ ] ") || content == "[ ]" {
                checked = false
                content = String(content.dropFirst(3)).trimmingCharacters(in: .whitespaces)
            } else if content.hasPrefix("[x] ") || content.hasPrefix("[X] ") || content == "[x]" || content == "[X]" {
                checked = true
                content = String(content.dropFirst(3)).trimmingCharacters(in: .whitespaces)
            }
            var itemLines = [content]
            itemLines.append(contentsOf: children.map { Self.dropIndent($0, upTo: strip) })
            var inner = BlockParser(lines: itemLines)
            items.append(MarkdownListItem(checked: checked, blocks: inner.parse()))

            // A blank line between the items of one list.
            var j = i
            while j < lines.count, lines[j].trimmingCharacters(in: .whitespaces).isEmpty { j += 1 }
            if j > i, j < lines.count, let next = Self.listMarker(lines[j]),
               next.indent <= base + 1, next.ordered == first.ordered {
                i = j
            }
        }
        return .list(ordered: first.ordered, start: first.number, items: items)
    }

    private func isTableStart(at index: Int) -> Bool {
        guard index + 1 < lines.count, lines[index].contains("|") else { return false }
        return Self.isDelimiterRow(lines[index + 1])
    }

    private mutating func table() -> MarkdownBlock {
        let header = Self.cells(lines[i])
        let alignments: [MarkdownColumnAlignment] = Self.cells(lines[i + 1]).map { cell in
            let left = cell.hasPrefix(":"), right = cell.hasSuffix(":")
            if left && right { return .center }
            return right ? .trailing : .leading
        }
        i += 2
        var rows: [[String]] = []
        while i < lines.count {
            let line = lines[i]
            if line.trimmingCharacters(in: .whitespaces).isEmpty || !line.contains("|") { break }
            var row = Self.cells(line)
            if row.count < header.count { row += Array(repeating: "", count: header.count - row.count) }
            rows.append(Array(row.prefix(header.count)))
            i += 1
        }
        var aligns = alignments
        if aligns.count < header.count { aligns += Array(repeating: .leading, count: header.count - aligns.count) }
        return .table(header: header, alignments: Array(aligns.prefix(header.count)), rows: rows)
    }

    /// A paragraph, split around the images that stand on their own.
    private mutating func paragraph() -> [MarkdownBlock] {
        var body: [String] = []
        while i < lines.count {
            let line = lines[i]
            let trimmed = line.trimmingCharacters(in: .whitespaces)
            if trimmed.isEmpty { break }
            if !body.isEmpty && (Self.startsBlock(trimmed) || Self.listMarker(line) != nil || isTableStart(at: i)) { break }
            body.append(trimmed)
            i += 1
        }
        return Self.splitImages(body.joined(separator: "\n"))
    }

    // MARK: Lines

    private static let imagePattern = try! NSRegularExpression(
        pattern: #"!\[([^\]]*)\]\(\s*<?([^)\s>]+)>?(?:\s+"[^"]*")?\s*\)"#
    )

    /// Text and images of a paragraph, in order.
    static func splitImages(_ text: String) -> [MarkdownBlock] {
        let ns = text as NSString
        let matches = imagePattern.matches(in: text, range: NSRange(location: 0, length: ns.length))
        guard !matches.isEmpty else { return [.paragraph(text)] }
        var out: [MarkdownBlock] = []
        var cursor = 0
        for m in matches {
            let before = ns.substring(with: NSRange(location: cursor, length: m.range.location - cursor))
                .trimmingCharacters(in: .whitespacesAndNewlines)
            if !before.isEmpty { out.append(.paragraph(before)) }
            out.append(.image(alt: ns.substring(with: m.range(at: 1)), url: ns.substring(with: m.range(at: 2))))
            cursor = m.range.location + m.range.length
        }
        let after = ns.substring(from: cursor).trimmingCharacters(in: .whitespacesAndNewlines)
        if !after.isEmpty { out.append(.paragraph(after)) }
        return out
    }

    static func indent(_ line: String) -> Int {
        line.prefix(while: { $0 == " " }).count
    }

    static func dropIndent(_ line: String, upTo n: Int) -> String {
        String(line.dropFirst(min(n, indent(line))))
    }

    static func fence(_ trimmed: String) -> String? {
        if trimmed.hasPrefix("```") { return "```" }
        if trimmed.hasPrefix("~~~") { return "~~~" }
        return nil
    }

    static func isRule(_ trimmed: String) -> Bool {
        let chars = trimmed.filter { $0 != " " }
        guard chars.count >= 3, let c = chars.first, "-*_".contains(c) else { return false }
        return chars.allSatisfy { $0 == c }
    }

    static func heading(_ trimmed: String) -> MarkdownBlock? {
        let hashes = trimmed.prefix(while: { $0 == "#" }).count
        guard (1...6).contains(hashes) else { return nil }
        let rest = trimmed.dropFirst(hashes)
        guard rest.isEmpty || rest.first == " " else { return nil }
        var text = rest.trimmingCharacters(in: .whitespaces)
        // A closing run of #.
        if let r = text.range(of: #"\s+#+$"#, options: .regularExpression) { text.removeSubrange(r) }
        else if text.allSatisfy({ $0 == "#" }) { text = "" }
        return .heading(level: hashes, text: text)
    }

    static func listMarker(_ line: String) -> ListMarker? {
        let lead = Self.indent(line)
        let rest = line.dropFirst(lead)
        guard let c = rest.first else { return nil }
        if "-*+".contains(c) {
            let after = rest.dropFirst()
            guard after.isEmpty || after.first == " " else { return nil }
            let content = after.trimmingCharacters(in: .whitespaces)
            // "***" or "- - -" is a rule, not a list.
            if isRule(String(rest)) { return nil }
            return ListMarker(indent: lead, ordered: false, number: 0, content: content)
        }
        let digits = rest.prefix(while: { $0.isASCII && $0.isNumber })
        guard (1...9).contains(digits.count) else { return nil }
        let after = rest.dropFirst(digits.count)
        guard let d = after.first, d == "." || d == ")" else { return nil }
        let tail = after.dropFirst()
        guard tail.isEmpty || tail.first == " " else { return nil }
        return ListMarker(indent: lead, ordered: true, number: Int(digits) ?? 1,
                          content: tail.trimmingCharacters(in: .whitespaces))
    }

    static func startsBlock(_ trimmed: String) -> Bool {
        fence(trimmed) != nil || heading(trimmed) != nil || trimmed.hasPrefix(">") || isRule(trimmed)
    }

    static func isDelimiterRow(_ line: String) -> Bool {
        let parts = Self.cells(line)
        guard !parts.isEmpty, line.contains("-") else { return false }
        return parts.allSatisfy { cell in
            var body = Substring(cell)
            if body.hasPrefix(":") { body = body.dropFirst() }
            if body.hasSuffix(":") { body = body.dropLast() }
            return !body.isEmpty && body.allSatisfy { $0 == "-" }
        }
    }

    /// The cells of a row of a table. A pipe escaped with a backslash, or in
    /// code, stays in its cell.
    static func cells(_ line: String) -> [String] {
        var s = line.trimmingCharacters(in: .whitespaces)
        if s.hasPrefix("|") { s.removeFirst() }
        if s.hasSuffix("|") && !s.hasSuffix("\\|") { s.removeLast() }
        var cells: [String] = []
        var current = ""
        var inCode = false
        var escaped = false
        for ch in s {
            if escaped {
                if ch != "|" { current.append("\\") }
                current.append(ch)
                escaped = false
            } else if ch == "\\" {
                escaped = true
            } else if ch == "`" {
                inCode.toggle()
                current.append(ch)
            } else if ch == "|" && !inCode {
                cells.append(current.trimmingCharacters(in: .whitespaces))
                current = ""
            } else {
                current.append(ch)
            }
        }
        if escaped { current.append("\\") }
        cells.append(current.trimmingCharacters(in: .whitespaces))
        return cells
    }
}

// MARK: - Inline

/// Inline Markdown as attributed text: emphasis, strikethrough, code, links,
/// and addresses that are links without brackets.
enum MarkdownInline {
    private static let detector = try? NSDataDetector(types: NSTextCheckingResult.CheckingType.link.rawValue)

    static func attributed(_ text: String, style: Font.TextStyle) -> AttributedString {
        let options = AttributedString.MarkdownParsingOptions(
            interpretedSyntax: .inlineOnlyPreservingWhitespace,
            failurePolicy: .returnPartiallyParsedIfPossible
        )
        var result = (try? AttributedString(markdown: text, options: options)) ?? AttributedString(text)

        // Code: monospaced, on a tinted background.
        let codeRanges = result.runs
            .filter { $0.inlinePresentationIntent?.contains(.code) == true }
            .map(\.range)
        for range in codeRanges {
            result[range][AttributeScopes.SwiftUIAttributes.FontAttribute.self] =
                Font.system(MarkdownStyle.smaller(style), design: .monospaced)
            result[range][AttributeScopes.SwiftUIAttributes.BackgroundColorAttribute.self] =
                Theme.textSecondary.opacity(0.16)
        }

        // Addresses written without brackets.
        if let detector {
            let plain = String(result.characters)
            let ns = plain as NSString
            // From the end, so that a shorter label leaves the places of the
            // addresses before it as they are.
            for match in detector.matches(in: plain, range: NSRange(location: 0, length: ns.length)).reversed() {
                guard let url = match.url, url.scheme?.hasPrefix("http") == true,
                      let r = Range(match.range, in: plain) else { continue }
                let start = plain.distance(from: plain.startIndex, to: r.lowerBound)
                let length = plain.distance(from: r.lowerBound, to: r.upperBound)
                let lower = result.characters.index(result.startIndex, offsetBy: start)
                let upper = result.characters.index(lower, offsetBy: length)
                let range = lower..<upper
                if result[range].runs.contains(where: { $0.link != nil || $0.inlinePresentationIntent?.contains(.code) == true }) {
                    continue
                }
                if let label = GitHubLink.label(url) {
                    var short = AttributedString(label)
                    short.link = url
                    short[AttributeScopes.SwiftUIAttributes.FontAttribute.self] =
                        Font.system(style).weight(.medium)
                    result.replaceSubrange(range, with: short)
                } else {
                    result[range].link = url
                }
            }
        }

        // Links written as their own address: [https://github.com/…](…).
        let selfTitled: [(start: Int, length: Int, url: URL, label: String)] = result.runs.compactMap { run in
            guard let url = run.link, let label = GitHubLink.label(url) else { return nil }
            let text = String(result[run.range].characters)
            guard text == url.absoluteString else { return nil }
            let start = result.characters.distance(from: result.startIndex, to: run.range.lowerBound)
            return (start, text.count, url, label)
        }
        for link in selfTitled.reversed() {
            let lower = result.characters.index(result.startIndex, offsetBy: link.start)
            let upper = result.characters.index(lower, offsetBy: link.length)
            var short = AttributedString(link.label)
            short.link = link.url
            short[AttributeScopes.SwiftUIAttributes.FontAttribute.self] = Font.system(style).weight(.medium)
            result.replaceSubrange(lower..<upper, with: short)
        }
        return result
    }
}

/// A short label for an address of GitHub, as GitHub writes it:
/// a pull request or an issue is "repo#12", a commit "repo@1a2b3c4".
enum GitHubLink {
    static func label(_ url: URL) -> String? {
        guard url.host?.lowercased() == "github.com" else { return nil }
        let parts = url.path.split(separator: "/").map(String.init)
        guard parts.count >= 4 else { return nil }
        let repo = parts[1]
        switch parts[2] {
        case "pull", "issues":
            guard Int(parts[3]) != nil else { return nil }
            return "\(repo)#\(parts[3])"
        case "commit":
            return "\(repo)@\(parts[3].prefix(7))"
        default:
            return nil
        }
    }
}

enum MarkdownStyle {
    static func smaller(_ style: Font.TextStyle) -> Font.TextStyle {
        switch style {
        case .largeTitle, .title, .title2, .title3: return .body
        case .headline, .body: return .callout
        case .callout: return .subheadline
        case .subheadline: return .footnote
        default: return .caption
        }
    }

    static func heading(_ level: Int, base: Font.TextStyle) -> Font.TextStyle {
        let large = base == .body || base == .callout
        switch level {
        case 1: return large ? .title3 : .headline
        case 2: return large ? .headline : .callout
        default: return large ? .body : .subheadline
        }
    }
}

// MARK: - Views

private struct MarkdownBaseStyleKey: EnvironmentKey {
    static let defaultValue: Font.TextStyle = .subheadline
}

private struct MarkdownMutedKey: EnvironmentKey {
    static let defaultValue = false
}

private struct MarkdownListDepthKey: EnvironmentKey {
    static let defaultValue = 0
}

extension EnvironmentValues {
    fileprivate var markdownBaseStyle: Font.TextStyle {
        get { self[MarkdownBaseStyleKey.self] }
        set { self[MarkdownBaseStyleKey.self] = newValue }
    }

    fileprivate var markdownMuted: Bool {
        get { self[MarkdownMutedKey.self] }
        set { self[MarkdownMutedKey.self] = newValue }
    }

    fileprivate var markdownListDepth: Int {
        get { self[MarkdownListDepthKey.self] }
        set { self[MarkdownListDepthKey.self] = newValue }
    }
}

/// Markdown rendered as blocks: headings, lists and task lists, code, quotes,
/// tables, images and rules, as the web app shows them. It is as wide as its
/// content; `MarkdownText` fills the width.
struct MarkdownView: View {
    let content: String
    var style: Font.TextStyle = .subheadline

    var body: some View {
        MarkdownBlocks(blocks: MarkdownParser.parse(content), spacing: 8)
            .environment(\.markdownBaseStyle, style)
            .tint(Theme.accent)
    }
}

private struct MarkdownBlocks: View {
    let blocks: [MarkdownBlock]
    var spacing: CGFloat = 8

    var body: some View {
        VStack(alignment: .leading, spacing: spacing) {
            ForEach(Array(blocks.enumerated()), id: \.offset) { _, block in
                MarkdownBlockView(block: block)
            }
        }
    }
}

private struct MarkdownBlockView: View {
    let block: MarkdownBlock

    @Environment(\.markdownBaseStyle) private var style
    @Environment(\.markdownMuted) private var muted
    @Environment(\.markdownListDepth) private var depth

    private var color: Color { muted ? Theme.textSecondary : Theme.textPrimary }

    var body: some View {
        switch block {
        case .heading(let level, let text):
            Text(MarkdownInline.attributed(text, style: MarkdownStyle.heading(level, base: style)))
                .font(.system(MarkdownStyle.heading(level, base: style)).weight(.semibold))
                .foregroundStyle(muted ? Theme.textSecondary : Theme.textPrimary)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.top, level <= 2 ? 4 : 2)
                .accessibilityAddTraits(.isHeader)

        case .paragraph(let text):
            Text(MarkdownInline.attributed(text, style: style))
                .font(.system(style))
                .foregroundStyle(color)
                .fixedSize(horizontal: false, vertical: true)

        case .code(let language, let text):
            MarkdownCodeBlock(language: language, text: text)

        case .quote(let blocks):
            HStack(alignment: .top, spacing: 10) {
                RoundedRectangle(cornerRadius: 1)
                    .fill(Theme.textSecondary.opacity(0.35))
                    .frame(width: 3)
                MarkdownBlocks(blocks: blocks, spacing: 6)
                    .environment(\.markdownMuted, true)
            }
            .fixedSize(horizontal: false, vertical: true)

        case .list(let ordered, let start, let items):
            VStack(alignment: .leading, spacing: 4) {
                ForEach(Array(items.enumerated()), id: \.offset) { index, item in
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        marker(ordered: ordered, number: start + index, item: item)
                        MarkdownBlocks(blocks: item.blocks, spacing: 4)
                            .environment(\.markdownListDepth, depth + 1)
                            .opacity(item.checked == true ? 0.7 : 1)
                    }
                }
            }
            .padding(.leading, 2)

        case .table(let header, let alignments, let rows):
            MarkdownTable(header: header, alignments: alignments, rows: rows)

        case .image(let alt, let url):
            MarkdownImage(alt: alt, url: url)

        case .rule:
            Rectangle()
                .fill(Theme.border)
                .frame(height: 1)
                .padding(.vertical, 4)
        }
    }

    @ViewBuilder
    private func marker(ordered: Bool, number: Int, item: MarkdownListItem) -> some View {
        if let checked = item.checked {
            Image(systemName: checked ? "checkmark.square.fill" : "square")
                .font(.system(style))
                .foregroundStyle(checked ? Theme.accent : Theme.textSecondary)
                .accessibilityLabel(checked ? "Done" : "Not done")
        } else if ordered {
            Text("\(number).")
                .font(.system(style).monospacedDigit())
                .foregroundStyle(Theme.textSecondary)
        } else {
            Text(["•", "◦", "▪"][depth % 3])
                .font(.system(style))
                .foregroundStyle(Theme.textSecondary)
        }
    }
}

/// Fenced code: monospaced, scrolls sideways, and copies on a long press.
private struct MarkdownCodeBlock: View {
    let language: String
    let text: String

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if !language.isEmpty {
                Text(language)
                    .font(.caption2.monospaced())
                    .foregroundStyle(Theme.textSecondary)
                    .padding(.horizontal, 10)
                    .padding(.top, 6)
            }
            ScrollView(.horizontal, showsIndicators: false) {
                Text(text)
                    .font(.system(.footnote, design: .monospaced))
                    .foregroundStyle(Theme.textPrimary)
                    .fixedSize(horizontal: true, vertical: true)
                    .padding(10)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Theme.background.opacity(0.6))
        .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(Theme.border))
        .contextMenu {
            Button {
                UIPasteboard.general.string = text
            } label: {
                SwiftUI.Label("Copy code", systemImage: "doc.on.doc")
            }
        }
    }
}

/// A table: a header row, then the rows, and it scrolls sideways when wide.
private struct MarkdownTable: View {
    let header: [String]
    let alignments: [MarkdownColumnAlignment]
    let rows: [[String]]

    @Environment(\.markdownBaseStyle) private var style

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            Grid(alignment: .leading, horizontalSpacing: 0, verticalSpacing: 0) {
                GridRow {
                    ForEach(Array(header.enumerated()), id: \.offset) { column, cell in
                        cellView(cell, column: column)
                            .fontWeight(.semibold)
                            .gridColumnAlignment(alignments[column].horizontal)
                    }
                }
                .background(Theme.textSecondary.opacity(0.08))
                ForEach(Array(rows.enumerated()), id: \.offset) { _, row in
                    Rectangle().fill(Theme.border).frame(height: 1)
                        .gridCellUnsizedAxes(.horizontal)
                    GridRow {
                        ForEach(Array(row.enumerated()), id: \.offset) { column, cell in
                            cellView(cell, column: column)
                        }
                    }
                }
            }
            .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(Theme.border))
            .clipShape(RoundedRectangle(cornerRadius: 8))
        }
    }

    private func cellView(_ text: String, column: Int) -> some View {
        CappedWidth(max: 260) {
            Text(MarkdownInline.attributed(text, style: MarkdownStyle.smaller(style)))
                .font(.system(MarkdownStyle.smaller(style)))
                .foregroundStyle(Theme.textPrimary)
                .multilineTextAlignment(alignments[column] == .trailing ? .trailing : alignments[column] == .center ? .center : .leading)
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 6)
    }
}

/// Gives its content the width it wants, up to `max`, so that a long cell of a
/// table wraps rather than grows without end.
private struct CappedWidth: Layout {
    let max: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let view = subviews.first else { return .zero }
        let width = min(view.sizeThatFits(.unspecified).width, max)
        let size = view.sizeThatFits(ProposedViewSize(width: width, height: nil))
        return CGSize(width: width, height: size.height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        guard let view = subviews.first else { return }
        let width = min(view.sizeThatFits(.unspecified).width, max)
        view.place(at: bounds.origin, proposal: ProposedViewSize(width: width, height: bounds.height))
    }
}

/// An image of Markdown. A file of the task loads with the session of the
/// person; a tap opens it full screen.
private struct MarkdownImage: View {
    let alt: String
    let url: String

    @State private var viewing = false

    var body: some View {
        if let source = ImageSource(markdownURL: url, name: alt) {
            Button {
                viewing = true
            } label: {
                AttachmentThumbnail(source: source, maxHeight: 260)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(alt.isEmpty ? "Image" : alt)
            .fullScreenCover(isPresented: $viewing) {
                ImageViewer(sources: [source], start: source.id)
            }
        } else {
            Text(alt.isEmpty ? url : alt)
                .font(.footnote)
                .foregroundStyle(Theme.textSecondary)
        }
    }
}
