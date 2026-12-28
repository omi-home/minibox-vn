"use client";
import { CheckCircleIcon, CopyIcon } from "@phosphor-icons/react";
import { Button } from "@minibox/ui";
import { useEffect, useState } from "react";
import { messages } from "@/shared/model/messages";

type CopyResult = { status: "copied" | "failed" };

/**
 * Chép `text` vào clipboard; kết quả hiện trên nút rồi trở về nhãn cũ sau 2,5 giây kể từ lần bấm gần nhất.
 *
 * @param props - `text`: nội dung cần chép; `label`: nhãn khi chưa bấm.
 * @returns Nút chép.
 */
export const CopyButton = ({ text, label }: { text: string; label: string }) => {
  const [result, setResult] = useState<CopyResult>();

  useEffect(() => {
    if (!result) return;
    const timer = setTimeout(() => setResult(undefined), 2500);
    return () => clearTimeout(timer);
  }, [result]);

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text);
      setResult({ status: "copied" });
    } catch {
      setResult({ status: "failed" });
    }
  };

  const shown = result?.status === "copied" ? messages.copy.copied : result?.status === "failed" ? messages.copy.copyFailed : label;

  return (
    <Button variant="secondary" onClick={() => void copy()}>
      {result?.status === "copied" ? <CheckCircleIcon aria-hidden /> : <CopyIcon aria-hidden />}
      <span aria-live="polite">{shown}</span>
    </Button>
  );
};
