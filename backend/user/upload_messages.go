package user

import "github.com/Jumpst3r/amberglow/backend/oafetch"

// What a refused or failed upload or import tells the person who made it:
// what happened and what to do now. The dialogs, the browser extension and
// the import tray show these as they are, so the cause goes to the log
// (c.Error or logging) instead. Clients act on the status and "code", never
// on this text.
const (
	msgUploadFailed    = "The server couldn't save this file. Please try again in a moment."
	msgImportFailed    = "The server couldn't start this import. Please try again in a moment."
	msgNoFile          = "No file arrived. Choose it again."
	msgNotPDF          = "Only files ending in .pdf can be added here."
	msgPDFTooLarge     = "This PDF is over the 200 MB limit, so it can't be added."
	msgPDFNotChecked   = "The PDF couldn't be checked just now. Please try again in a moment."
	msgPDFScanned      = "This PDF looks like a scan, with no text to read. Add a version with selectable text instead."
	msgBadRequest      = "Something in that request couldn't be read. Reload the page and try again."
	msgNoWriteAccess   = "You can only read this collection, not add to it. Choose another one."
	msgCollectionGone  = "That collection no longer exists. Choose another one."
	msgUploadExpired   = "This upload has expired or was already added. If the paper isn't in your library, upload it again."
	msgImportGone      = "This import can't be found. It may have been removed."
	msgImportUnread    = "This import's progress couldn't be read just now. Please try again in a moment."
	msgPDFGone         = "The uploaded PDF is no longer on the server. Please upload it again."
	msgRetryNotFailed  = "This import hasn't failed, so there is nothing to retry."
	msgRetryBatch      = "A library import can't be retried. Import the file again instead."
	msgBadLink         = "That doesn't look like a web address. Paste the whole link, starting with https://."
	msgHostUnsupported = "PDFs can only be fetched from " + oafetch.ImportHostsLabel + ". From anywhere else, download the PDF and upload it."
	msgHostBusy        = "The site this paper is on is busy right now. Please try again in a moment."
	msgDownloadFailed  = "The PDF couldn't be downloaded from that site. Try again later, or download it yourself and upload the file."
	msgLinkNotPDF      = "That link doesn't lead to a PDF. Paste the link of the PDF itself, or download it and upload the file."
	msgDOILookupFailed = "That DOI couldn't be looked up just now. Please try again in a moment."
	msgNotZotero       = "That isn't a Zotero export. Choose the .zip or .rdf file Zotero made."

	msgZoteroUploadGone   = "This upload has expired. Start the import again."
	msgZoteroUploadBroken = "The file didn't arrive in one piece. Start the import again."
)
