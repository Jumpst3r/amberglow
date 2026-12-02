// Package websnapshot turns a web page snapshot saved by Zotero (an HTML file
// and, for older snapshots, the image files beside it) into a plain PDF, so a
// saved web page goes through the same ingestion, reader, highlights and
// verbatim quote checks as any paper.
//
// A snapshot is a stranger's web page: scripts, trackers, forms, iframes and
// references to anything on the internet or the local network. Rendering it
// the way a browser would means loading those references, which from inside
// the ingestion tier is server-side request forgery. So this package does not
// render the page at all. It reads the text and structure out of the HTML and
// typesets them itself, and the only resources it ever reads are bytes
// already in the export.
//
// No network, by three independent locks:
//
//   - The package imports nothing that can open a connection. TestNoNetworkImports
//     fails the build if that ever changes, including through a dependency.
//   - The conversion runs in a child process started through parserexec: the
//     seccomp filter refuses socket(2), Landlock (where the kernel has it)
//     refuses TCP and limits the filesystem to the snapshot's own directory,
//     one scratch directory and the system libraries, and the child gets no
//     credentials in its environment.
//   - Every reference in the page is resolved by rules that cannot reach the
//     network: an image is either a data: URI or a relative path that stays
//     inside the snapshot's directory. http(s):, protocol-relative, file:,
//     absolute paths, <base href>, srcset and CSS url() are dropped without
//     being looked at further.
//
// Hostile input is bounded rather than trusted: the HTML size, the number of
// nodes, the text, the images (count, bytes and decoded pixels, checked from
// the header before decoding) and the pages are all capped, and the child
// runs under rlimits and a deadline. Images are decoded by Go's own decoders
// and re-encoded, so the PDF never carries image bytes the page author chose
// to poppler. The PDF itself has no JavaScript, actions or link annotations.
//
// Only the Latin, Greek and Cyrillic scripts of the embedded Noto Sans are
// supported; a page mostly in another script is refused rather than turned
// into question marks.
package websnapshot
