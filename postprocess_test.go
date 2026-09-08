package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestStripRunningFurnitureRemovesFootersWithVaryingPageNumbers(t *testing.T) {
	t.Parallel()

	pages := []string{
		"Erste Seite.\n\nwww.example.de Seite 1/4",
		"Zweite Seite.\n\nwww.example.de Seite 2 /4",
		"Dritte Seite mit angehängtem Fuß www.example.de Seite 3/4",
		"Vierte Seite.\n\nwww.example.de Seite 4 /4",
	}
	content := "Erste Seite.\n\n**www.example.de Seite 1/4**\n\nZweite Seite.\n\n**www.example.de Seite 2 /4**" +
		"\n\n**Dritte Seite mit angehängtem Fuß www.example.de Seite 3/4**\n\nVierte Seite.\n\n**www.example.de Seite 4 /4**"
	want := "Erste Seite.\n\nZweite Seite.\n\n**Dritte Seite mit angehängtem Fuß**\n\nVierte Seite."

	if got := postProcess(content, pages); got != want {
		t.Fatalf("content mismatch\nwant: %q\n got: %q", want, got)
	}
}

func TestStripRunningFurnitureRemovesHeaders(t *testing.T) {
	t.Parallel()

	bodies := []string{
		"Die Einleitung beschreibt den Auftrag.",
		"Danach folgt eine Übersicht der Beteiligten.",
		"Der dritte Teil nennt die Fristen.",
		"Anschließend werden Kosten geschätzt.",
		"Zum Schluss stehen offene Punkte.",
		"Ein Anhang listet die Quellen.",
	}
	var pages []string
	var builder strings.Builder
	for _, body := range bodies {
		page := "ACME Confidential\n\n" + body
		pages = append(pages, page)
		builder.WriteString(page + "\n\n")
	}

	got := postProcess(builder.String(), pages)
	if strings.Contains(got, "Confidential") {
		t.Fatalf("running header survived: %q", got)
	}
	if !strings.Contains(got, "Ein Anhang listet die Quellen.") {
		t.Fatalf("body text was removed: %q", got)
	}
}

func TestStripRunningFurnitureRemovesBarePageNumbersOnlyOnOwnLine(t *testing.T) {
	t.Parallel()

	bodies := []string{
		"Der Auftrag umfasst 7 Teilleistungen.",
		"Wartung wird gesondert vereinbart.",
		"Die Abnahme erfolgt schriftlich.",
		"Fristen gelten ab Vertragsschluss.",
		"Änderungen bedürfen der Textform.",
		"Nebenabreden bestehen nicht.",
	}
	var pages []string
	for number, body := range bodies {
		pages = append(pages, fmt.Sprintf("%s\n\n%d", body, number+1))
	}
	content := strings.Join(pages, "\n\n")

	got := postProcess(content, pages)
	if strings.Contains(got, "\n2\n") || strings.HasSuffix(got, "\n6") {
		t.Fatalf("page numbers survived: %q", got)
	}
	if !strings.Contains(got, "Der Auftrag umfasst 7 Teilleistungen.") {
		t.Fatalf("body numbers were removed: %q", got)
	}
}

func TestStripRunningFurnitureKeepsTextThatDoesNotRepeat(t *testing.T) {
	t.Parallel()

	pages := []string{"Alpha eins.", "Beta zwei.", "Gamma drei.", "Delta vier.", "Epsilon fünf."}
	content := strings.Join(pages, "\n\n")

	if got := postProcess(content, pages); got != content {
		t.Fatalf("content changed\nwant: %q\n got: %q", content, got)
	}
}

func TestStripRunningFurnitureNeedsEnoughPages(t *testing.T) {
	t.Parallel()

	pages := []string{"Text www.example.de Seite 1/2", "Text www.example.de Seite 2/2"}
	content := strings.Join(pages, "\n\n")

	if got := postProcess(content, pages); got != content {
		t.Fatalf("content changed\nwant: %q\n got: %q", content, got)
	}
}

func TestRestoreBulletListsFoldsSymbolGlyphsIntoListItems(t *testing.T) {
	t.Parallel()

	content := "Vorspann:\n\n\uf0b7\n\nErster Punkt\n\no\n\nZweiter Punkt\n\n\uf0a7\n\nDritter\nPunkt"
	want := "Vorspann:\n\n- Erster Punkt\n\n- Zweiter Punkt\n\n- Dritter\n  Punkt"

	if got := restoreBulletLists(content); got != want {
		t.Fatalf("content mismatch\nwant: %q\n got: %q", want, got)
	}
}

func TestRestoreBulletListsDropsGlyphsWithoutAnItem(t *testing.T) {
	t.Parallel()

	content := "Vorspann:\n\n\uf0b7\n\n## Überschrift\n\nText mit \uf0b7 mitten drin"
	want := "Vorspann:\n\n## Überschrift\n\nText mit  mitten drin"

	if got := restoreBulletLists(content); got != want {
		t.Fatalf("content mismatch\nwant: %q\n got: %q", want, got)
	}
}

func TestRestoreBulletListsKeepsOrdinaryText(t *testing.T) {
	t.Parallel()

	content := "Ein Absatz.\n\no ist ein Buchstabe.\n\n- Bereits eine Liste"
	if got := restoreBulletLists(content); got != content {
		t.Fatalf("content changed\nwant: %q\n got: %q", content, got)
	}
}

func TestDemoteCoverPageHeadingsKeepsTitleAndDemotesTheRest(t *testing.T) {
	t.Parallel()

	cover := "## Leistungsbeschreibung\n\nELS Einführung\n\n## Einsatzleitsystem\n\n2025-001"
	pages := []string{cover, "## 1. Allgemeines\n\nRumpf."}
	content := cover + "\n\n## 1. Allgemeines\n\nRumpf."
	want := "## Leistungsbeschreibung\n\nELS Einführung\n\n**Einsatzleitsystem**\n\n2025-001\n\n## 1. Allgemeines\n\nRumpf."

	if got := postProcess(content, pages); got != want {
		t.Fatalf("content mismatch\nwant: %q\n got: %q", want, got)
	}
}

func TestDemoteCoverPageHeadingsSkipsContentRichFirstPages(t *testing.T) {
	t.Parallel()

	body := strings.Repeat("Wort ", maxCoverPageWords+1)
	first := "## 1. Einleitung\n\n" + body + "\n\n## 2. Grundlagen\n\nWeiteres."
	pages := []string{first, "## 3. Schluss\n\nEnde."}
	content := first + "\n\n## 3. Schluss\n\nEnde."

	got := postProcess(content, pages)
	if !strings.Contains(got, "## 2. Grundlagen") {
		t.Fatalf("heading on a content page was demoted: %q", got)
	}
}

func TestStripUniformBoldRemovesBoldOnlyWhenItCarriesNoInformation(t *testing.T) {
	t.Parallel()

	paragraph := "**" + strings.Repeat("Fließtext ", 40) + "**"
	uniform := paragraph + "\n\n" + paragraph
	if got := stripUniformBold(uniform); strings.Contains(got, "**") {
		t.Fatalf("uniform bold survived: %q", got)
	}

	mixed := uniform + "\n\n" + strings.Repeat("Normaler Text ", 40)
	if got := stripUniformBold(mixed); !strings.Contains(got, "**") {
		t.Fatalf("meaningful bold was removed: %q", got)
	}
}

func TestStripUniformBoldIgnoresTablesAndImages(t *testing.T) {
	t.Parallel()

	paragraph := "**" + strings.Repeat("Fließtext ", 40) + "**"
	content := paragraph + "\n\n| a | b |\n| --- | --- |\n| 1 | 2 |\n\n![](image_0.png)\n\n" + paragraph

	if got := stripUniformBold(content); strings.Contains(got, "**") {
		t.Fatalf("uniform bold survived next to a table: %q", got)
	}
}

func TestTidyMarkdownDropsLeftoverEmphasisAndBlankRuns(t *testing.T) {
	t.Parallel()

	got := tidyMarkdown("Absatz **\n\n****\n\n\n\nWeiter   \n")
	want := "Absatz**\n\nWeiter"
	if got != want {
		t.Fatalf("content mismatch\nwant: %q\n got: %q", want, got)
	}
}
