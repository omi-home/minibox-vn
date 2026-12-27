"use client";
import { Alert, Button, Dialog, DialogContent } from "@minibox/ui";
import { CopyButton } from "@/shared/components/CopyButton";
import { messages } from "@/shared/model/messages";

const text = messages.activationLink;

/**
 * Hộp thoại hiện link kích hoạt một lần. Link chỉ nằm trong bộ nhớ của trang: không đưa vào URL hay storage.
 *
 * @param props - `name` là tên nhân viên, `url` là link kích hoạt, `fresh` là tài khoản vừa tạo (sai là cấp lại link),
 * `onClose` chạy khi đóng.
 * @returns Hộp thoại đang mở.
 */
export const LinkDialog = ({ name, url, fresh, onClose }: { name: string; url: string; fresh: boolean; onClose: () => void }) => (
  <Dialog open onOpenChange={(open) => !open && onClose()}>
    <DialogContent
      title={fresh ? text.createdTitle(name) : text.renewedTitle(name)}
      description={text.description}
      footer={
        <Button variant="secondary" onClick={onClose}>
          {text.close}
        </Button>
      }
    >
      <Alert tone="warning" title={text.warningTitle}>
        {text.warningBody}
      </Alert>
      <code className="block rounded-box bg-surface-sunken p-3 font-mono text-xs break-all shadow-inset">{url}</code>
      <CopyButton text={url} label={text.copy} />
    </DialogContent>
  </Dialog>
);
