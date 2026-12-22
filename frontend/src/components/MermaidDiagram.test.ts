import { describe, it, expect } from "vitest";
import { sanitizeMermaidCode } from "../lib/mermaidUtils";

// Reserved characters are neutralized by quoting the label — Mermaid's own
// "this is text, not syntax" marker. HTML entities (`&#124;`) would render
// literally at securityLevel "strict", which escapes the ampersand.

describe("sanitizeMermaidCode", () => {
  // ── Pipe characters in rectangular labels ──────────────────────────────

  it("quotes rectangular node labels containing pipe characters", () => {
    const input = "flowchart TD\n    E[Update state: M = M + |C_i|]";
    const result = sanitizeMermaidCode(input);
    expect(result).toContain('E["Update state: M = M + |C_i|"]');
  });

  it("does NOT escape pipe characters in edge labels (-->|label|)", () => {
    const input = "flowchart TD\n    B -->|M within bound| C[Execute PSI]";
    const result = sanitizeMermaidCode(input);
    // The edge label delimiters must remain as pipe characters
    expect(result).toContain("-->|M within bound|");
  });

  it("renders the full failing flowchart without altering edges or node IDs", () => {
    const input = `flowchart TD
    A[Run i: Client submits set C_i] --> B[Server checks cumulative input size M]
    B -->|M within bound| C[Execute PSI]
    C --> D[Return intersection]
    D --> E[Update state: M = M + |C_i|]
    E --> F[Store compact state]

    B -->|M exceeds bound| G[Abort or Reject]

    subgraph Across Runs
        A
        B
        C
        D
        E
        F
        G
    end`;
    const result = sanitizeMermaidCode(input);
    // Pipe in node label is neutralized by quoting
    expect(result).toContain('E["Update state: M = M + |C_i|"]');
    // Edge labels keep their pipes
    expect(result).toContain("-->|M within bound|");
    expect(result).toContain("-->|M exceeds bound|");
    // Other labels are unchanged
    expect(result).toContain("A[Run i: Client submits set C_i]");
    expect(result).toContain("G[Abort or Reject]");
  });

  // ── Curly braces in rectangular labels ─────────────────────────────────

  it("quotes rectangular node labels containing { and }", () => {
    const input = "flowchart LR\n    A[g^{x} = h^{y}]";
    const result = sanitizeMermaidCode(input);
    expect(result).toContain('A["g^{x} = h^{y}"]');
  });

  // ── Multi-line labels ───────────────────────────────────────────────────

  it("collapses a two-line rectangular label onto one line using <br/>", () => {
    const input = "flowchart TD\n    A[First line\n    second line]";
    const result = sanitizeMermaidCode(input);
    expect(result).toContain('A["First line<br/>second line"]');
    expect(result).not.toContain("\n    second line]");
  });

  it("collapses a three-line rectangular label onto one line", () => {
    const input = "flowchart TD\n    A[Line one\n    line two\n    line three]";
    const result = sanitizeMermaidCode(input);
    expect(result).toContain('A["Line one<br/>line two<br/>line three"]');
  });

  // ── Literal \n escape sequences in rectangular labels ──────────────────

  it("converts literal \\n escape sequences inside rectangular node labels to <br/>", () => {
    const input =
      "flowchart TD\n    A[Server Setup\\nChoose z\\nPublish g]";
    const result = sanitizeMermaidCode(input);
    expect(result).toContain('A["Server Setup<br/>Choose z<br/>Publish g"]');
    // The raw backslash-n must be gone
    expect(result).not.toContain("\\n");
  });

  it("converts mixed actual newlines and literal \\n sequences inside rectangular labels", () => {
    const input = "flowchart TD\n    A[Line one\\nLine two\n    Line three]";
    const result = sanitizeMermaidCode(input);
    expect(result).toContain('A["Line one<br/>Line two<br/>Line three"]');
  });

  // ── Curly braces in pipe-delimited edge labels ──────────────────────────

  it("quotes pipe-delimited edge labels containing { and }", () => {
    const input =
      "flowchart TD\n    H -->|Send {tg_j}| I[Client receives tags]";
    const result = sanitizeMermaidCode(input);
    expect(result).toContain('-->|"Send {tg_j}"|');
    // Node label must be untouched (nothing reserved in it)
    expect(result).toContain("I[Client receives tags]");
  });

  it("does not alter an edge label that contains no curly braces", () => {
    const input = "flowchart TD\n    A -->|Send X| B[Server]";
    const result = sanitizeMermaidCode(input);
    expect(result).toContain("-->|Send X|");
  });

  // ── A full flowchart combining the cases above ──────────────────────────

  it("sanitizes the full PSI protocol flowchart that caused the original rendering error", () => {
    const input = [
      "flowchart TD",
      "    A[Server Setup\\nChoose z and bound t\\nPublish g, g^z, ..., g^(z^t)] --> B[Client hashes inputs\\nh(c_i) = H(c_i)]",
      "    B --> C[Client builds polynomial A(z)\\nEncodes prod(h(c_i)+z)]",
      "    C --> D[Compute accumulator X' = g^{prod(h(c_i)+z)}]",
      "    D --> E[Blind with random r\\nX = (X')^r]",
      "    E -->|Send X| F[Server receives X]",
      "    F --> G[Server hashes inputs\\nh(s_j) = H(s_j)]",
      "    G --> H[Compute server tags\\ntg_j = F(f_{z,X}(h(s_j)))]",
      "    H -->|Send {tg_j}| I[Client computes witness tags tg'_i]",
      "    I --> J[Client compares {tg'_i} and {tg_j}]",
      "    J --> K[Output S intersect C]",
    ].join("\n");

    const result = sanitizeMermaidCode(input);

    // Literal \n in node labels → <br/>, and the label is quoted
    expect(result).toContain(
      'A["Server Setup<br/>Choose z and bound t<br/>Publish g, g^z, ..., g^(z^t)"]',
    );
    expect(result).toContain('B["Client hashes inputs<br/>h(c_i) = H(c_i)"]');
    // { } in node labels → quoted label
    expect(result).toContain(
      'D["Compute accumulator X\' = g^{prod(h(c_i)+z)}"]',
    );
    expect(result).toContain('J["Client compares {tg\'_i} and {tg_j}"]');
    // { } in edge labels → quoted label
    expect(result).toContain('-->|"Send {tg_j}"|');
    // Plain edge labels must remain intact
    expect(result).toContain("-->|Send X|");
  });

  // ── Pass-through for valid syntax ───────────────────────────────────────

  it("leaves a well-formed flowchart unchanged", () => {
    const input = "flowchart TD\n    A[Start] --> B[End]";
    expect(sanitizeMermaidCode(input)).toBe(input);
  });

  it("leaves a sequence diagram with math mode ($$...$$) unchanged", () => {
    const input = `sequenceDiagram
    autonumber
    participant 1 as $$\\alpha$$
    participant 2 as $$\\beta$$
    1->>2: Solve: $$\\sqrt{2+2}$$
    2-->>1: Answer: $$2$$
    Note right of 2: $$\\sqrt{2+2}=\\sqrt{4}=2$$`;
    // sanitizeMermaidCode must not corrupt sequence diagram syntax
    expect(sanitizeMermaidCode(input)).toBe(input);
  });

  it("leaves the state-diagram start and end marker alone", () => {
    // `[*]` is a diagram element, not a label: quoting it would render the
    // literal text "*" where the start/end node belongs.
    const input = "stateDiagram-v2\n    [*] --> Queued\n    Queued --> [*]";
    expect(sanitizeMermaidCode(input)).toBe(input);
  });

  it("does not quote a label the model already quoted", () => {
    const result = sanitizeMermaidCode('flowchart LR\n    A["Already {quoted}"] --> B[plain]');
    expect(result).toContain('A["Already {quoted}"]');
    expect(result).not.toContain('""');
  });

  it("does not mistake a pipe inside a quoted node label for an edge delimiter", () => {
    const result = sanitizeMermaidCode("flowchart TD\n    A[Output |C_i|] --> B[x]");
    expect(result).toContain('A["Output |C_i|"]');
    expect(result).toContain("B[x]");
  });

  it("keeps a double quote inside a label from closing the quoting early", () => {
    const result = sanitizeMermaidCode('flowchart TD\n    A[say "hi" {now}]');
    expect(result).toBe('flowchart TD\n    A["say \u201dhi\u201d {now}"]');
  });

  it("does not escape pipe characters that are part of edge labels in a sequence diagram", () => {
    // Sequence diagrams don't use [] labels so nothing should change
    const input =
      "sequenceDiagram\n    A->>B: send |data|\n    B-->>A: ack";
    expect(sanitizeMermaidCode(input)).toBe(input);
  });
});

// ── Flowchart labels read by shape ──────────────────────────────────────
// Parentheses, brackets and quotes are syntax in a flowchart label, and
// models write them all the time ("Retry (after timeout)"). Each case
// below failed to parse in Mermaid 12 before it was quoted.

describe("sanitizeMermaidCode: flowchart labels", () => {
  it("leaves a flowchart with nothing reserved exactly as written", () => {
    const input = `flowchart TD
    A[Thread interrupted at resume point] --> B[First-stage handler]
    B --> C[Stage 2 handler: notifications disabled]
    D --> E[Find a RET byte on the instruction's code page]
    E --> F[Pass code, data and stack addresses to the stub]`;
    expect(sanitizeMermaidCode(input)).toBe(input);
  });

  it("quotes a label with parentheses in every node shape", () => {
    const input = [
      "flowchart TD",
      "  A[Retry (after timeout)] --> B(f(x) = y)",
      "  B --> C{is (x) set?}",
      "  C --> D([stadium (x)])",
      "  D --> E((circle (x)))",
      "  E --> F[(db (x))]",
      "  F --> G[[sub (x)]]",
      "  G --> H{{hex (x)}}",
      "  H --> I>flag (x)]",
    ].join("\n");
    const result = sanitizeMermaidCode(input);
    for (const node of [
      'A["Retry (after timeout)"]',
      'B("f(x) = y")',
      'C{"is (x) set?"}',
      'D(["stadium (x)"])',
      'E(("circle (x)"))',
      'F[("db (x)")]',
      'G[["sub (x)"]]',
      'H{{"hex (x)"}}',
      'I>"flag (x)"]',
    ]) expect(result).toContain(node);
  });

  it("keeps a shape's own brackets out of the label", () => {
    const input = "flowchart LR\n  A([Start]) --> B[(Store)] --> C((End)) --> D[[Call]]";
    expect(sanitizeMermaidCode(input)).toBe(input);
  });

  it("reads brackets inside a label as text", () => {
    expect(sanitizeMermaidCode("flowchart TD\n  A[CALL[EXIT]] --> B[x]")).toBe('flowchart TD\n  A["CALL[EXIT]"] --> B[x]');
  });

  it("quotes a label holding a double quote, with typographic quotes inside", () => {
    expect(sanitizeMermaidCode('flowchart TD\n  A[say "hi" now] --> B')).toBe('flowchart TD\n  A["say ”hi” now"] --> B');
  });

  it("quotes an edge label with parentheses", () => {
    expect(sanitizeMermaidCode("flowchart TD\n  A -->|on retry (timeout)| B")).toBe('flowchart TD\n  A -->|"on retry (timeout)"| B');
    expect(sanitizeMermaidCode("flowchart TD\n  A -.->|f(x)| B")).toBe('flowchart TD\n  A -.->|"f(x)"| B');
  });

  it("quotes a subgraph title", () => {
    expect(sanitizeMermaidCode("flowchart TD\n  subgraph S1 [Enclave (trusted)]\n    A\n  end"))
      .toBe('flowchart TD\n  subgraph S1 ["Enclave (trusted)"]\n    A\n  end');
  });

  it("ends a label at the bracket an edge follows", () => {
    expect(sanitizeMermaidCode("flowchart TD\n  A[a (b)] --> B[c (d)] & C[e]:::hot; D[f (g)]"))
      .toBe('flowchart TD\n  A["a (b)"] --> B["c (d)"] & C[e]:::hot; D["f (g)"]');
  });

  it("leaves styles, comments, quoted labels and the @{} shape syntax alone", () => {
    const input = [
      "%% a comment (with parentheses)",
      "flowchart TD",
      '  A["already (quoted)"] --> B@{ shape: rect, label: "x (y)" }',
      "  style A fill:rgb(255,0,0)",
      "  classDef hot fill:#f96",
      "  %% A[not (a node)]",
    ].join("\n");
    expect(sanitizeMermaidCode(input)).toBe(input);
  });

  it("reads `graph` the same as `flowchart`", () => {
    expect(sanitizeMermaidCode("graph LR\n  A[x (y)] --> B")).toBe('graph LR\n  A["x (y)"] --> B');
  });

  it("leaves parentheses alone outside flowcharts", () => {
    const input = "sequenceDiagram\n  A->>B: call f(x) [optional]\n  B-->>A: ok (200)";
    expect(sanitizeMermaidCode(input)).toBe(input);
  });
});
