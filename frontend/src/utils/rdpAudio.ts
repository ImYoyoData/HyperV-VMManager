// 远程桌面音频播放。
//
// IronRDP 的 audio_playback 回调会送來 16 位小端 PCM（wave）、服务器音量
// 和 close 消息。这里用 Web Audio API 排队播放；默认静音，只有用户主动
// 打开声音时才创建/恢复 AudioContext，符合浏览器的自动播放策略。
import type { RdpAudioMessage } from "./rdpConsole";

export class RdpAudioPlayer {
  private context: AudioContext | null = null;
  private gain: GainNode | null = null;
  private sources = new Set<AudioBufferSourceNode>();
  private nextPlayAt = 0;
  private enabled = false;
  private volume = 0.7;
  private serverVolume = 1;
  private unlockAttached = false;

  // 自动登录时没有用户手势，AudioContext 会停在 suspended；
  // 在任意一次点击/按键里恢复播放，避免“开关已打开却没有声音”。
  private readonly unlock = () => {
    if (!this.enabled) return;
    void this.context?.resume().catch(() => {
      // 浏览器仍拒绝时保持静音，下一次交互会再试。
    });
  };

  setEnabled(enabled: boolean): void {
    this.enabled = enabled;
    if (enabled) {
      this.ensureContext();
      this.attachUnlock();
      void this.context?.resume().catch(() => {
        // 浏览器拒绝恢复时保持静音，下一次用户点击会再试。
      });
      this.applyGain();
    } else {
      this.detachUnlock();
      this.stopAll();
    }
  }

  setVolume(volume: number): void {
    this.volume = Math.min(1, Math.max(0, volume));
    this.applyGain();
  }

  /** 处理一条 audio_playback 消息；静音时直接丢弃 PCM。 */
  handle(message: RdpAudioMessage): void {
    if (!message || typeof message !== "object") return;
    switch (message.type) {
      case "wave":
        if (!this.enabled) return;
        this.playWave(message);
        return;
      case "volume":
        this.serverVolume = Math.max(
          0,
          Math.min(1, ((message.left ?? 1) + (message.right ?? 1)) / 2)
        );
        this.applyGain();
        return;
      case "close":
        this.stopAll();
        this.serverVolume = 1;
        return;
      default: {
        // 保持对 RdpAudioMessage 联合类型的穷尽检查：以后新增消息类型时
        // 这里会直接编译失败，而不是被静默忽略。
        const exhaustive: never = message.type;
        void exhaustive;
        return;
      }
    }
  }

  reset(): void {
    this.enabled = false;
    this.detachUnlock();
    this.stopAll();
    this.serverVolume = 1;
  }

  dispose(): void {
    this.detachUnlock();
    this.stopAll();
    this.gain?.disconnect();
    this.gain = null;
    if (this.context) {
      void this.context.close().catch(() => {
        // 忽略关闭失败。
      });
      this.context = null;
    }
  }

  private attachUnlock(): void {
    if (this.unlockAttached || typeof window === "undefined") return;
    this.unlockAttached = true;
    window.addEventListener("pointerdown", this.unlock, true);
    window.addEventListener("keydown", this.unlock, true);
  }

  private detachUnlock(): void {
    if (!this.unlockAttached || typeof window === "undefined") return;
    this.unlockAttached = false;
    window.removeEventListener("pointerdown", this.unlock, true);
    window.removeEventListener("keydown", this.unlock, true);
  }

  private ensureContext(): void {
    if (this.context) return;
    const Ctor = window.AudioContext;
    if (!Ctor) return;
    try {
      this.context = new Ctor();
      this.gain = this.context.createGain();
      this.gain.connect(this.context.destination);
      this.applyGain();
    } catch {
      this.context = null;
      this.gain = null;
    }
  }

  private applyGain(): void {
    if (!this.gain) return;
    const value = this.enabled ? this.volume * this.serverVolume : 0;
    this.gain.gain.setTargetAtTime(value, this.context?.currentTime ?? 0, 0.01);
  }

  private playWave(message: RdpAudioMessage): void {
    const context = this.context;
    const gain = this.gain;
    if (!context || !gain) return;
    if (context.state === "suspended") {
      void context.resume().catch(() => {
        // 没有用户手势时会被拒绝；unlock 监听会在下一次交互时恢复。
      });
    }
    const sampleRate = Number(message.sampleRate) || 0;
    const channels = Number(message.channels) || 0;
    const data = message.data;
    if (!data || sampleRate <= 0 || channels <= 0 || data.byteLength < 2) return;

    const frameBytes = channels * 2;
    const frames = Math.floor(data.byteLength / frameBytes);
    if (frames <= 0) return;

    let buffer: AudioBuffer;
    try {
      buffer = context.createBuffer(channels, frames, sampleRate);
    } catch {
      return;
    }
    const view = new DataView(data.buffer, data.byteOffset, data.byteLength);
    for (let channel = 0; channel < channels; channel++) {
      const samples = buffer.getChannelData(channel);
      let offset = channel * 2;
      for (let frame = 0; frame < frames; frame++) {
        samples[frame] = view.getInt16(offset, true) / 32768;
        offset += frameBytes;
      }
    }

    const source = context.createBufferSource();
    source.buffer = buffer;
    source.connect(gain);
    source.onended = () => {
      this.sources.delete(source);
    };

    const now = context.currentTime;
    // 音频排队过多会让声音越来越滞后；超过 0.8 秒就丢掉旧缓冲重新对齐，
    // 否则已排队的旧片段会和新的重叠在一起。
    if (this.nextPlayAt < now || this.nextPlayAt - now > 0.8) {
      this.stopAll();
      this.nextPlayAt = now + 0.05;
    }
    try {
      source.start(this.nextPlayAt);
      this.nextPlayAt += buffer.duration;
      this.sources.add(source);
    } catch {
      this.sources.delete(source);
    }
  }

  private stopAll(): void {
    for (const source of this.sources) {
      try {
        source.stop();
      } catch {
        // 已经停止时忽略。
      }
    }
    this.sources.clear();
    this.nextPlayAt = 0;
  }
}
