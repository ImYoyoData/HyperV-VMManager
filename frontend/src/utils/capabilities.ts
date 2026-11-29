import type { HostCapabilities, HostInfo } from "../api";

// 以下判断只决定“是否显示配置项”。真正的提交校验仍由后端完成，
// 但前端先隐藏不支持的能力，避免用户填完配置才看到报错。
// 能力读取不到时保守处理：宁可少显示，也不显示一个点了会失败的高级选项。

export function supportsNestedVirtualization(
  caps: HostCapabilities | null | undefined,
  host?: HostInfo | null
): boolean {
  if (caps) return caps.nestedVirtualization === true;
  // 旧版后端或能力读取失败时，按 Hyper-V 版本 / 系统 Build 判断。
  if (!host) return false;
  const text = `${host.hyperVVersion || ""} ${host.osName || ""}`;
  const match = /(\d+)\.(\d+)\.(\d+)/.exec(text);
  if (!match) return false;
  return Number(match[3]) >= 17763;
}

export function supportsTpm(
  caps: HostCapabilities | null | undefined,
  generation: number
): boolean {
  return generation === 2 && caps?.tpm === true;
}

export function supportsSecureBoot(
  caps: HostCapabilities | null | undefined,
  generation: number
): boolean {
  return generation === 2 && caps?.secureBoot === true;
}

export function secureBootTemplates(caps: HostCapabilities | null | undefined): {
  label: string;
  value: string;
}[] {
  const labels: Record<string, string> = {
    MicrosoftWindows: "Microsoft Windows",
    MicrosoftUEFICertificateAuthority: "Microsoft UEFI 证书颁发机构",
    OpenSourceShieldedVM: "开源受防护 VM",
  };
  const values = caps?.secureBootTemplates?.length
    ? caps.secureBootTemplates
    : ["MicrosoftWindows", "MicrosoftUEFICertificateAuthority"];
  return values.map((value) => ({ value, label: labels[value] ?? value }));
}

export function supportsVmq(caps: HostCapabilities | null | undefined): boolean {
  return caps?.vmq === true;
}

export function supportsSriov(caps: HostCapabilities | null | undefined): boolean {
  return caps?.sriov === true;
}

export function supportsIpsec(caps: HostCapabilities | null | undefined): boolean {
  return caps?.ipsecOffload === true;
}

export function supportsHwThreads(caps: HostCapabilities | null | undefined): boolean {
  return caps?.hwThreadsPerCore === true;
}

export function supportsVbs(caps: HostCapabilities | null | undefined): boolean {
  return caps?.vbs === true;
}

export function supportsProcessorMigration(
  caps: HostCapabilities | null | undefined
): boolean {
  return caps?.processorMigration !== false;
}

export function supportsEncryptTraffic(
  caps: HostCapabilities | null | undefined
): boolean {
  return caps?.encryptTraffic !== false;
}
