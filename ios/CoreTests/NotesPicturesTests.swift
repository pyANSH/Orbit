// SPDX-License-Identifier: GPL-3.0-or-later
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

/// Pictures written inside a note (docs/NOTES.md 1 and 4): where they point, and how the reader parses them. The same
/// cases as Android's VaultPicturesTest.
final class NotesPicturesTests: XCTestCase {
    private let note = "Meetings/2026-12-09 — Pricing review.md"

    func testCandidatesAreNextToTheNoteFirstThenFromTheRoot() {
        XCTAssertEqual(Vault.candidates(from: note, target: "shot.png"), ["Meetings/shot.png", "shot.png"])
        XCTAssertEqual(Vault.candidates(from: note, target: "./shot.png"), ["Meetings/shot.png", "shot.png"])
        XCTAssertEqual(Vault.candidates(from: note, target: "a/./b/shot.png"), ["Meetings/a/b/shot.png", "a/b/shot.png"])
        // A sub folder of the note's folder, as Orbit writes a meeting's screenshots.
        XCTAssertEqual(Vault.candidates(from: note, target: "2026-12-09 — Pricing review/shots/0007.jpg"),
                       ["Meetings/2026-12-09 — Pricing review/shots/0007.jpg", "2026-12-09 — Pricing review/shots/0007.jpg"])
        // ../ climbs to the parent folder; past the vault's root it is refused (the root's try too).
        XCTAssertEqual(Vault.candidates(from: note, target: "../Files/x.png"), ["Files/x.png"])
        XCTAssertEqual(Vault.candidates(from: "A/B/n.md", target: "../../Files/x.png"), ["Files/x.png"])
        XCTAssertEqual(Vault.candidates(from: note, target: "../../etc/passwd"), [])
        XCTAssertEqual(Vault.candidates(from: "top.md", target: "../x.png"), [])
        // A note at the top: one place to look. A leading / starts at the root. A \ is a /.
        XCTAssertEqual(Vault.candidates(from: "top.md", target: "pics/x.png"), ["pics/x.png"])
        XCTAssertEqual(Vault.candidates(from: note, target: "/Files/x.png"), ["Files/x.png"])
        XCTAssertEqual(Vault.candidates(from: note, target: "pics\\x.png"), ["Meetings/pics/x.png", "pics/x.png"])
        XCTAssertEqual(Vault.candidates(from: note, target: "  "), [])
        XCTAssertNil(Vault.normalize("a/../../b"))
        XCTAssertEqual(Vault.normalize("a/../b"), "b")
    }

    private func pic(_ s: String) -> MdTarget? {
        let spans = Markdown.inline(s)
        XCTAssertEqual(spans.count, 1, s)
        return spans.first?.link
    }

    func testPicturesAreParsedWithTheirEscapes() {
        XCTAssertEqual(pic("![Pricing slide](2026-12-09%20—%20Pricing%20review/shots/0007.jpg)"),
                       .picture(target: "2026-12-09 — Pricing review/shots/0007.jpg", alt: "Pricing slide", wiki: false))
        // %28 %29 %23 %3F %25 %3C %3E %22: brackets, # ? % < > " of a name.
        XCTAssertEqual(pic("![a](Shots%20%28old%29/%231%20why%3F/100%25%20%3Cx%3E%22.png)"),
                       .picture(target: "Shots (old)/#1 why?/100% <x>\".png", alt: "a", wiki: false))
        // <…>: spaces and a ")" written as they are.
        XCTAssertEqual(pic("![a](<my shots/a (1).png>)"), .picture(target: "my shots/a (1).png", alt: "a", wiki: false))
        XCTAssertEqual(pic("![](x.png \"a title\")"), .picture(target: "x.png", alt: "", wiki: false))
        // Obsidian: by name, a |300 is a size and no caption.
        XCTAssertEqual(pic("![[shot.png|300]]"), .picture(target: "shot.png", alt: "", wiki: true))
        XCTAssertEqual(pic("![[shot.png|300x200]]"), .picture(target: "shot.png", alt: "", wiki: true))
        XCTAssertEqual(pic("![[shot.png|The board]]"), .picture(target: "shot.png", alt: "The board", wiki: true))
        // The label until it loads is the caption, else the file's name.
        XCTAssertEqual(Markdown.inline("![](s/0007.jpg)").first?.text, "🖼 0007.jpg")
    }

    func testWebPicturesAndOtherFilesStayLinks() {
        XCTAssertEqual(pic("![web](https://example.org/a.png)"), .url("https://example.org/a.png"))
        XCTAssertNil(pic("![x](data:image/png;base64,AAAA)"))
        XCTAssertEqual(pic("![x](Plan.md)"), .note("Plan.md"))
        XCTAssertEqual(pic("![[map.svg]]"), .note("map.svg")) // SVG is never shown
    }

    func testAPictureLineBecomesItsOwnBlock() {
        let md = "Before the slide.\n![Pricing slide](shots/0007.jpg)\n![](shots/0008.jpg)\n\n[Transcript](t%20x/transcript.md)\n\nSee ![a](b.png) here."
        XCTAssertEqual(Markdown.parse(md), [
            .paragraph([MdSpan(text: "Before the slide.")]),
            .image(target: "shots/0007.jpg", alt: "Pricing slide", wiki: false),
            .image(target: "shots/0008.jpg", alt: "", wiki: false),
            .paragraph([MdSpan(text: "Transcript", link: .note("t x/transcript.md"))]),
            .paragraph([MdSpan(text: "See")]),
            .image(target: "b.png", alt: "a", wiki: false),
            .paragraph([MdSpan(text: "here.")]),
        ])
        // In a list it stays a link the reader opens.
        guard case .item(_, _, _, let spans)? = Markdown.parse("- ![a](b.png)").first else { return XCTFail("not an item") }
        XCTAssertEqual(spans.first?.link, .picture(target: "b.png", alt: "a", wiki: false))
    }

    func testPicturesAndLinksResolveAgainstTheVault() {
        let paths = ["Meetings/2026-12-09 — Pricing review/shots/0007.jpg", "Meetings/2026-12-09 — Pricing review/transcript.md",
                     "Files/Logo.PNG", "shot.png"]
        func at(_ t: String, wiki: Bool = false) -> String? {
            Vault.picturePath(t, wiki: wiki, from: note, paths: paths, links: [])
        }
        XCTAssertEqual(at("2026-12-09 — Pricing review/shots/0007.jpg"), "Meetings/2026-12-09 — Pricing review/shots/0007.jpg")
        // From the root when it isn't next to the note; the vault's own spelling.
        XCTAssertEqual(at("files/logo.png"), "Files/Logo.PNG")
        XCTAssertEqual(at("shot.png"), "shot.png")
        // Not in the list (yet): the first place to try. Out of the vault: none.
        XCTAssertEqual(at("new.png"), "Meetings/new.png")
        XCTAssertNil(at("../../x.png"))
        // ![[Logo.PNG]] by name, wherever it is; or as the PC resolved it.
        XCTAssertEqual(at("logo.png", wiki: true), "Files/Logo.PNG")
        XCTAssertEqual(Vault.picturePath("board.png", wiki: true, from: note, paths: [],
                                         links: [VaultLink(target: "board.png", path: "Files/Board.png")]), "Files/Board.png")
        // A relative link to another note: next to the note first, then as the PC resolved it.
        XCTAssertEqual(Vault.linkPath("2026-12-09 — Pricing review/transcript.md", from: note, paths: paths, links: []),
                       "Meetings/2026-12-09 — Pricing review/transcript.md")
        XCTAssertEqual(Vault.linkPath("Ideas", from: note, paths: paths, links: [VaultLink(target: "Ideas", path: "Ideas.md")]), "Ideas.md")
        XCTAssertNil(Vault.linkPath("Nope", from: note, paths: paths, links: []))
    }
}
