// The "Tags ↔ labels" block of the WEEEK sync screen (spec/screens.md, "Блок
// «Теги ↔ метки»"): the map "WEEEK tag ↔ iterion label", injective both ways.
// The screen warns about the labels that start a bot; it never refuses them.

import { Trash2 } from "lucide-react";
import { useId } from "react";

import type { WeeekTag } from "@/api/weeek";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Input";
import { BlockCard, describedBy, ListNote, Problems, RowMarks, type BlockProps } from "./blockParts";
import { tagMarks, type Mark } from "./rowMarks";
import { SearchPicker } from "./SearchPicker";
import {
  checkTags,
  newRowKey,
  violationLine,
  type PlacedViolation,
  type TagCheck,
  type TagDraft,
} from "./settingsModel";
import { t } from "./texts";
import type { ListState } from "./useSettingsLists";

const rowId = (part: string, key: number) => `weeek-tag-${part}-${key}`;

/** A tag's title: from the list, else the cached one, else its number. */
function tagTitle(tagId: number | null, list: WeeekTag[], cached?: string): string {
  if (tagId === null) return "";
  return list.find((x) => x.id === tagId)?.title || cached || t("tags.idSuffix", { id: tagId });
}

export function TagsBlock(props: BlockProps) {
  const ids = useId();
  const { mode, values, lists } = props;
  const title = t("tags.heading");

  if (mode === "locked") {
    return (
      <BlockCard title={title}>
        <p className="text-micro text-fg-muted">{t("block.needsToken")}</p>
      </BlockCard>
    );
  }

  const tags = mode === "edit" ? lists.tags : null;
  const note = values.tagMap.length > 0 && <p className="text-micro text-fg-muted">{t("tags.triggerNote")}</p>;
  const intro = (
    <>
      <p className="text-micro text-fg-muted">{t("tags.lead")}</p>
      <p className="text-micro text-fg-muted">{t("tags.hint")}</p>
    </>
  );

  if (mode === "view") {
    return (
      <BlockCard title={title}>
        {intro}
        {values.tagMap.length === 0 ? (
          <p className="text-micro text-fg-muted">{t("tags.empty")}</p>
        ) : (
          <ul className="space-y-2" aria-label={title}>
            {values.tagMap.map((row) => (
              <li key={row.key}>
                <p className="flex flex-wrap items-center gap-2">
                  <span className="font-medium">{tagTitle(row.tagId, [], row.tagTitle)}</span>
                  <span aria-hidden="true">↔</span>
                  <span className="font-mono">{row.label}</span>
                </p>
                <RowMarks marks={tagMarks(row, tags)} idPrefix={rowId("mark", row.key)} />
              </li>
            ))}
          </ul>
        )}
        {note}
      </BlockCard>
    );
  }

  const checks = checkTags(values.tagMap);
  const problems =
    checks.reduce((n, c) => n + (c.incomplete ? 1 : 0) + (c.tagDuplicate ? 1 : 0) + (c.labelDuplicate ? 1 : 0), 0) +
    props.violations.filter((p) => p.place.at === "tag" && values.tagMap.some((r) => p.place.at === "tag" && r.key === p.place.key)).length;

  const changeRow = (key: number, patch: Partial<TagDraft>) =>
    props.change(
      { tagMap: values.tagMap.map((r) => (r.key === key ? { ...r, ...patch } : r)) },
      (p) => p.at === "tag" && p.key === key,
    );
  const add = () => {
    const key = newRowKey();
    props.change({ tagMap: [...values.tagMap, { key, tagId: null, label: "" }] });
    props.focus(rowId("tag", key));
  };
  const cachedTitle = (id: number | null) => values.tagMap.find((r) => r.tagId === id)?.tagTitle;

  return (
    <BlockCard title={title} problems={problems}>
      {intro}
      <ListNote list={lists.tags} emptyText={t("tags.listEmpty")} onRetry={lists.loadTags} disabled={props.disabled} />
      <datalist id={`${ids}-labels`}>
        {lists.labels.map((label) => (
          <option key={label} value={label} />
        ))}
      </datalist>

      {values.tagMap.length === 0 && <p className="text-micro text-fg-muted">{t("tags.empty")}</p>}
      <ul className="space-y-3">
        {values.tagMap.map((row, i) => (
          <li key={row.key}>
            <TagRow
              row={row}
              index={i}
              check={checks[i]!}
              otherTag={(id) => tagTitle(id, lists.tags.items, cachedTitle(id))}
              violations={props.violations.filter((p) => p.place.at === "tag" && p.place.key === row.key)}
              lineOf={(p) => violationLine(p, values)}
              marks={tagMarks(row, tags)}
              tags={lists.tags}
              labelList={`${ids}-labels`}
              disabled={props.disabled}
              onChange={(patch) => changeRow(row.key, patch)}
              onRemove={() => props.change({ tagMap: values.tagMap.filter((r) => r.key !== row.key) })}
            />
          </li>
        ))}
      </ul>
      <Button size="md" variant="secondary" onClick={add} disabled={props.disabled}>
        {t("tags.add")}
      </Button>
      {note}
    </BlockCard>
  );
}

function TagRow(props: {
  row: TagDraft;
  index: number;
  check: TagCheck;
  otherTag: (id: number | null) => string;
  violations: PlacedViolation[];
  lineOf: (p: PlacedViolation) => string;
  marks: Mark[];
  tags: ListState<WeeekTag>;
  labelList: string;
  disabled: boolean;
  onChange: (patch: Partial<TagDraft>) => void;
  onRemove: () => void;
}) {
  const ids = useId();
  const { row, check, tags } = props;
  const name = tagTitle(row.tagId, tags.items, row.tagTitle);

  const tag: { id: string; text: string }[] = [];
  const label: { id: string; text: string }[] = [];
  if (check.incomplete) {
    (row.tagId === null ? tag : label).push({ id: `${ids}-incomplete`, text: t("tags.incomplete") });
  }
  if (check.tagDuplicate) {
    tag.push({
      id: `${ids}-tag-duplicated`,
      text: t("tags.tagDuplicated", { tag: name, label: check.tagDuplicate.label }),
    });
  }
  if (check.labelDuplicate) {
    label.push({
      id: `${ids}-label-duplicated`,
      text: t("tags.labelDuplicated", {
        label: row.label.trim(),
        tag: props.otherTag(check.labelDuplicate.tagId) || "—",
      }),
    });
  }
  props.violations.forEach((p, i) => {
    (p.v.field.endsWith(".label") ? label : tag).push({ id: `${ids}-server-${i}`, text: props.lineOf(p) });
  });
  const markIds = props.marks.map((m) => `${ids}-${m.id}`);

  return (
    <fieldset className="space-y-2 rounded border border-border-default p-3" disabled={props.disabled}>
      <legend id={`${ids}-legend`} className="px-1 text-micro font-medium uppercase text-fg-muted">
        {t("tags.row", { n: props.index + 1 })}
      </legend>
      <div className="grid gap-3 sm:grid-cols-[1fr_auto_1fr_auto] sm:items-end">
        <div className="space-y-1">
          <label id={`${ids}-tag`} htmlFor={rowId("tag", row.key)} className="block text-micro font-medium text-fg-default">
            {t("tags.tag")}
          </label>
          <SearchPicker
            id={rowId("tag", row.key)}
            labelledBy={`${ids}-legend ${ids}-tag`}
            describedBy={describedBy(...tag.map((m) => m.id), ...markIds)}
            invalid={tag.length > 0}
            disabled={props.disabled}
            busy={tags.status === "loading"}
            text={row.tagId === null ? t("address.choose") : `${name} ${t("tags.idSuffix", { id: row.tagId })}`}
            empty={row.tagId === null}
            options={tags.items.map((x) => ({
              id: String(x.id),
              label: x.title,
              detail: t("tags.idSuffix", { id: x.id }),
            }))}
            selectedId={row.tagId === null ? null : String(row.tagId)}
            status={tags.status === "loading" ? t("list.loading") : null}
            onPick={(id) =>
              props.onChange({ tagId: Number(id), tagTitle: tags.items.find((x) => x.id === Number(id))?.title })
            }
          />
        </div>
        <span aria-hidden="true" className="hidden pb-2 sm:block">
          ↔
        </span>
        <div className="space-y-1">
          <label id={`${ids}-label`} htmlFor={rowId("label", row.key)} className="block text-micro font-medium text-fg-default">
            {t("tags.label")}
          </label>
          <Input
            id={rowId("label", row.key)}
            size="md"
            list={props.labelList}
            aria-labelledby={`${ids}-legend ${ids}-label`}
            aria-describedby={describedBy(...label.map((m) => m.id))}
            error={label.length > 0}
            autoComplete="off"
            value={row.label}
            onChange={(e) => props.onChange({ label: e.target.value })}
          />
        </div>
        <Button
          size="md"
          variant="ghost"
          aria-label={t("tags.remove", { tag: name || "—", label: row.label.trim() || "—" })}
          onClick={props.onRemove}
        >
          <Trash2 className="h-4 w-4" aria-hidden />
        </Button>
      </div>
      <Problems messages={[...tag, ...label]} />
      <RowMarks marks={props.marks} idPrefix={ids} />
    </fieldset>
  );
}
