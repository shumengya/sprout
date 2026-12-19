import { el } from "../../lib/dom";
import s from "./Runtime.module.css";

export type ScopedRow = [scope: string, row: HTMLElement];

export function scopeGroups(rows: ScopedRow[], empty: string, projectEmpty = empty) {
  const global: HTMLElement[] = [], project: HTMLElement[] = [];
  for (const [scope, row] of rows) (scope === "项目" ? project : global).push(row);
  function group(title: string, items: HTMLElement[], placeholder: string) {
    const block = el("div", s.group, el("h3", "", title), ...items);
    block.role = "group";
    block.ariaLabel = title;
    if (!items.length) block.append(el("p", s.placeholder, placeholder));
    return block;
  }
  return [group("全局", global, empty), el("hr", s.divider), group("项目级", project, projectEmpty)];
}
