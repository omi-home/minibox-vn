"use client";
import { CheckCircleIcon, CopyIcon } from "@phosphor-icons/react";
import { Button } from "@minibox/ui";
import { useEffect, useState } from "react";
import { messages } from "@/shared/messages";

type CopyState = "idle" | "copied" | "failed";

/**
 * Chép `text` vào clipboard; kết quả hiện trên nút rồi trở về nhãn cũ sau 2,5 giây.
 *
 * @param props - `text`: nội dung cần chép; `label`: nhãn khi chưa bấm.
 * @returns Nút chép.
 */
export const CopyButton = ({ text, label }: { text: string; label: string }) => {
  const [state, setState] = useState<CopyState>("idle");

  useEffect(() => {
    if (state === "idle") return;
    const timer = setTimeout(() => setState("idle"), 2500);
    return () => clearTimeout(timer);
  }, [state]);

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text);
      setState("copied");
    } catch {
      setState("failed");
    }
  };

  return (
    <Button variant="secondary" onClick={() => void copy()}>
      {state === "copied" ? <CheckCircleIcon aria-hidden /> : <CopyIcon aria-hidden />}
      {state === "copied" ? messages.copy.copied : state === "failed" ? messages.copy.copyFailed : label}
    </Button>
  );
};
