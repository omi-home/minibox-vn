"use client";
import { PlusIcon, TrashIcon } from "@phosphor-icons/react";
import { Button, Input, RadioGroup, Select } from "@minibox/ui";
import { messages } from "@/shared/model/messages";
import { type Draft, draftErrors, ownerRole } from "../model/assignments";

const text = messages.assignment;

/**
 * Các ô chọn vai trò và phạm vi của một nhân viên; Chủ shop bị khóa ở toàn hệ thống.
 *
 * @param props - `value` là các phân công đang sửa, `onChange` nhận danh sách mới, `roles` là các vai trò để chọn,
 * `showErrors` là hiện lỗi (sau khi đã bấm lưu).
 * @returns Một khối cho mỗi phân công và nút thêm vai trò.
 */
export const AssignmentEditor = ({
  value,
  onChange,
  roles,
  showErrors,
}: {
  value: Draft[];
  onChange: (drafts: Draft[]) => void;
  roles: { code: string; name: string }[];
  showErrors: boolean;
}) => {
  const errors = draftErrors(value);
  const edit = (i: number, patch: Partial<Draft>) => onChange(value.map((d, j) => (j === i ? { ...d, ...patch } : d)));
  return (
    <div className="space-y-4">
      {value.map((d, i) => {
        const owner = d.role === ownerRole;
        const limited = d.limited && !owner;
        const error = showErrors ? errors[i] : "";
        const roleError = error === text.errors.role || error === text.errors.duplicate;
        const alert = error && (
          <p role="alert" className="text-sm text-danger">
            {error}
          </p>
        );
        return (
          <fieldset key={i} className="space-y-4 rounded-lg border border-border p-4">
            <legend className="sr-only">{text.legend(i + 1)}</legend>
            <div className="flex items-end gap-2">
              <div className="min-w-0 flex-1">
                <Select label={messages.staff.roleLabel} required placeholder={text.rolePlaceholder} value={d.role} onChange={(e) => edit(i, { role: e.target.value })}>
                  {roles.map((r) => (
                    <option key={r.code} value={r.code}>
                      {r.name}
                    </option>
                  ))}
                </Select>
              </div>
              <Button variant="ghost" aria-label={text.remove(i + 1)} className="w-11 px-0 text-danger" onClick={() => onChange(value.filter((_, j) => j !== i))}>
                <TrashIcon aria-hidden />
              </Button>
            </div>
            {roleError && alert}
            <RadioGroup
              label={text.scope}
              disabled={owner}
              value={limited ? "limited" : "all"}
              onValueChange={(v) => edit(i, { limited: v === "limited" })}
              options={[
                { value: "all", label: text.scopeAll },
                { value: "limited", label: text.scopeLimited },
              ]}
            />
            {limited && (
              <div className="grid gap-4 sm:grid-cols-2">
                <Input label={text.farms} value={d.farms} onChange={(e) => edit(i, { farms: e.target.value })} hint={text.farmsHint} className="font-mono" />
                <Input label={text.warehouses} value={d.warehouses} onChange={(e) => edit(i, { warehouses: e.target.value })} hint={text.warehousesHint} className="font-mono" />
              </div>
            )}
            {!roleError && alert}
          </fieldset>
        );
      })}
      <Button variant="secondary" onClick={() => onChange([...value, { role: "", limited: false, farms: "", warehouses: "" }])}>
        <PlusIcon aria-hidden />
        {text.add}
      </Button>
    </div>
  );
};
