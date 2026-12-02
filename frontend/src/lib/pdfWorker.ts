// react-pdf's own copy of pdf.js: pdf.js recognises a worker by instanceof,
// so the worker must come from the copy the documents are opened with.
import { pdfjs } from "react-pdf";
import pdfWorkerUrl from "pdfjs-dist/build/pdf.worker.min.mjs?url";

pdfjs.GlobalWorkerOptions.workerSrc = pdfWorkerUrl;

/** Bytes per Range request when pdf.js streams a PDF from its URL. Larger than
 *  pdf.js's 64KB default: a page's fonts and images span many chunks, and
 *  every chunk is a round trip. */
const RANGE_CHUNK_BYTES = 512 * 1024;

interface PdfDocumentOptions {
  worker: InstanceType<typeof pdfjs.PDFWorker>;
  rangeChunkSize: number;
  disableAutoFetch: boolean;
}

let options: PdfDocumentOptions | null = null;

/**
 * The options every pdf.js document in the app opens with: one worker for all
 * of them. Left to itself pdf.js starts a worker per document (the viewer,
 * the reading overlay over it, each export), and a trace of an ordinary
 * session showed one still alive for every paper opened. A worker passed in
 * is never destroyed with a document, so this one lives for the page.
 *
 * Created on first use, and the same object every time: react-pdf reloads a
 * document whenever its `options` prop changes identity.
 */
export function pdfDocumentOptions(): PdfDocumentOptions {
  options ??= {
    worker: new pdfjs.PDFWorker(),
    rangeChunkSize: RANGE_CHUNK_BYTES,
    // A streamed open reads the whole file on one request and asks by Range
    // only for chunks a page needs before the stream reaches them. Auto-fetch
    // would also request every remaining chunk by Range, downloading most of
    // the file a second time alongside the stream. (Ignored for blob opens.)
    disableAutoFetch: true,
  };
  return options;
}
