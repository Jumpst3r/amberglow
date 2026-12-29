import { useEffect, useId, useState, type ReactNode } from "react";
import {
  ANNOTATION_STYLES,
  HIGHLIGHT_COLORS,
  type AnnotationStyle,
  type HighlightColor,
} from "../../lib/highlights";
import {
  getDefaultColor,
  getDefaultStyle,
  saveDefaultColor,
  saveDefaultStyle,
} from "../pdf/constants";
import {
  ALIGN_LABELS,
  FONT_STACKS,
  LEADING_VALUES,
  MEASURE_VALUES,
  SIZE_MAX,
  SIZE_MIN,
  isDefaultPrefs,
  loadReadingFonts,
  type Align,
  type AnswerFont,
  type Leading,
  type Measure,
} from "../../lib/readingPrefs";
import { useReadingPrefs } from "../../hooks/useReadingPrefs";
import { onSyncedPref, readSyncedPref, writeSyncedPref } from "../../lib/uiPrefs";
import { useThemePref, type ThemePref } from "../../hooks/useThemePref";
import { Card, Row, Section, Segmented, type SegmentedOption } from "./ui";
import LibraryPicksSetting from "./LibraryPicksSetting";
import DiscoveryExclusions from "./DiscoveryExclusions";
import StartOver from "./StartOver";

/**
 * Everything that decides how the app looks, in one place. Each control also
 * exists beside the thing it changes (the theme in the sidebar, "Aa" in the
 * answer toolbar, the PDF toolbar, the library chrome); this is the index.
 *
 * Every control writes through the synced preferences, so a change follows
 * the account to other devices.
 */

function ThemeIcon({ children }: { children: ReactNode }) {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      {children}
    </svg>
  );
}

const THEMES: SegmentedOption<ThemePref>[] = [
  {
    key: "light",
    label: "Light",
    icon: (
      <ThemeIcon>
        <circle cx="12" cy="12" r="4" />
        <path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4" />
      </ThemeIcon>
    ),
  },
  {
    key: "dark",
    label: "Dark",
    icon: <ThemeIcon><path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z" /></ThemeIcon>,
  },
  {
    key: "system",
    label: "System",
    title: "Follow this device",
    icon: (
      <ThemeIcon>
        <rect x="2" y="3" width="20" height="14" rx="2" />
        <path d="M8 21h8M12 17v4" />
      </ThemeIcon>
    ),
  },
];

/** A setting chosen from a few named options. */
function ChoiceRow<T extends string>({
  label,
  help,
  options,
  value,
  onChange,
}: {
  label: string;
  help?: string;
  options: SegmentedOption<T>[];
  value: T;
  onChange: (key: T) => void;
}) {
  const id = useId();
  return (
    <Row
      label={label}
      labelId={id}
      help={help}
      control={<Segmented options={options} value={value} onChange={onChange} labelledBy={id} />}
    />
  );
}

export default function AppearanceTab() {
  const { prefs, update, reset } = useReadingPrefs();
  const [theme, setTheme] = useThemePref();
  const [color, setColor] = useState<HighlightColor>(getDefaultColor);
  const [style, setStyle] = useState<AnnotationStyle>(getDefaultStyle);
  const [density, setDensity] = useState<"comfortable" | "compact">(
    () => (readSyncedPref("lib-density") === "compact" ? "compact" : "comfortable"),
  );
  const sizeId = useId();
  const colorId = useId();

  // The same preference is settable from the PDF and library toolbars, and
  // arrives from the account at sign-in, so this panel reflects rather than owns.
  useEffect(() => onSyncedPref("hl-default-color", () => setColor(getDefaultColor())), []);
  useEffect(() => onSyncedPref("hl-default-style", () => setStyle(getDefaultStyle())), []);
  useEffect(() => onSyncedPref("lib-density", (value) => {
    setDensity(value === "compact" ? "compact" : "comfortable");
  }), []);

  // Each typeface is named in its own letters, so all of them are needed here.
  useEffect(loadReadingFonts, []);

  const chooseColor = (next: HighlightColor) => { setColor(next); saveDefaultColor(next); };
  const chooseStyle = (next: AnnotationStyle) => { setStyle(next); saveDefaultStyle(next); };
  const chooseDensity = (next: "comfortable" | "compact") => {
    setDensity(next);
    writeSyncedPref("lib-density", next);
  };

  const sizeSpan = SIZE_MAX - SIZE_MIN;
  const sizeFill = sizeSpan > 0 ? ((prefs.size - SIZE_MIN) / sizeSpan) * 100 : 0;

  return (
    <div className="settings-stack">
      <Section title="Theme">
        <Card>
          <ChoiceRow<ThemePref>
            label="Color theme"
            help={theme === "system" ? "Following this device’s light or dark setting." : undefined}
            options={THEMES}
            value={theme}
            onChange={setTheme}
          />
        </Card>
      </Section>

      <Section
        title="Answer text"
        description="How generated answers are set. Also behind “Aa” in the answer toolbar."
        action={
          !isDefaultPrefs(prefs) && (
            <button type="button" className="settings-btn settings-btn--quiet" onClick={reset}>
              Reset to defaults
            </button>
          )
        }
      >
        <Card>
          <ChoiceRow<AnswerFont>
            label="Typeface"
            value={prefs.font}
            onChange={(font) => update({ font })}
            options={(Object.keys(FONT_STACKS) as AnswerFont[]).map((key) => ({
              key,
              label: FONT_STACKS[key].label,
              title: FONT_STACKS[key].hint,
              style: { fontFamily: FONT_STACKS[key].stack },
            }))}
          />

          <Row
            label="Text size"
            htmlFor={sizeId}
            control={
              <div className="settings-slider">
                <button
                  type="button"
                  className="settings-slider__step"
                  aria-label="Smaller text"
                  disabled={prefs.size <= SIZE_MIN}
                  onClick={() => update({ size: prefs.size - 1 })}
                >
                  <span className="settings-slider__glyph settings-slider__glyph--small" aria-hidden="true">A</span>
                </button>
                <input
                  id={sizeId}
                  type="range"
                  className="settings-range"
                  style={{ "--range-fill": `${sizeFill}%` } as React.CSSProperties}
                  min={SIZE_MIN}
                  max={SIZE_MAX}
                  step={1}
                  value={prefs.size}
                  aria-valuetext={`${prefs.size} pixels`}
                  onChange={(e) => update({ size: Number(e.target.value) })}
                />
                <button
                  type="button"
                  className="settings-slider__step"
                  aria-label="Larger text"
                  disabled={prefs.size >= SIZE_MAX}
                  onClick={() => update({ size: prefs.size + 1 })}
                >
                  <span className="settings-slider__glyph settings-slider__glyph--large" aria-hidden="true">A</span>
                </button>
                <output className="settings-slider__value" htmlFor={sizeId}>{prefs.size}px</output>
              </div>
            }
          />

          <ChoiceRow<Leading>
            label="Line height"
            value={prefs.leading}
            onChange={(leading) => update({ leading })}
            options={(Object.keys(LEADING_VALUES) as Leading[]).map((key) => ({
              key,
              label: LEADING_VALUES[key].label,
            }))}
          />

          <ChoiceRow<Measure>
            label="Line length"
            value={prefs.measure}
            onChange={(measure) => update({ measure })}
            options={(Object.keys(MEASURE_VALUES) as Measure[]).map((key) => ({
              key,
              label: MEASURE_VALUES[key].label,
            }))}
          />

          <ChoiceRow<Align>
            label="Alignment"
            value={prefs.align}
            onChange={(align) => update({ align })}
            options={(Object.keys(ALIGN_LABELS) as Align[]).map((key) => ({
              key,
              label: ALIGN_LABELS[key],
            }))}
          />

          {/* A paragraph of the real thing, set with the choices above it. */}
          <div className="settings-preview" aria-hidden="true">
            <span className="settings-preview__label">Preview</span>
            <p className="settings-preview__text answer-text">
              Retrieval-augmented generation grounds an answer in the papers you
              uploaded, so every claim it makes can be traced back to a page you
              can open and read for yourself.
            </p>
          </div>
        </Card>
      </Section>

      <Section
        title="Highlights"
        description="Defaults for new annotations. Existing ones keep what they were made with."
      >
        <Card>
          <Row
            label="Color"
            labelId={colorId}
            control={
              <div className="settings-swatches" role="radiogroup" aria-labelledby={colorId}>
                {HIGHLIGHT_COLORS.map((c) => (
                  <button
                    key={c.id}
                    type="button"
                    role="radio"
                    aria-checked={color === c.id}
                    aria-label={c.label}
                    title={c.label}
                    className={`settings-swatch${color === c.id ? " settings-swatch--on" : ""}`}
                    style={{ "--swatch": c.rgba, "--swatch-edge": c.accent } as React.CSSProperties}
                    onClick={() => chooseColor(c.id)}
                  />
                ))}
              </div>
            }
          />
          <ChoiceRow<AnnotationStyle>
            label="Style"
            value={style}
            onChange={chooseStyle}
            options={ANNOTATION_STYLES.map((s) => ({ key: s.id, label: s.label, title: s.hint }))}
          />
        </Card>
      </Section>

      <Section title="Library">
        <Card>
          <ChoiceRow<"comfortable" | "compact">
            label="Row density"
            help="Compact fits more papers on screen."
            value={density}
            onChange={chooseDensity}
            options={[
              { key: "comfortable", label: "Comfortable" },
              { key: "compact", label: "Compact" },
            ]}
          />
          <LibraryPicksSetting />
          <DiscoveryExclusions />
        </Card>
      </Section>

      <StartOver />
    </div>
  );
}
