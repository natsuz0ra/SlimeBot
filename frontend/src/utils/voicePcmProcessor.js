class SpeechPcmProcessor extends AudioWorkletProcessor {
  constructor() {
    super()
    this.frame = new Float32Array(4096)
    this.used = 0
    this.weight = 0
    this.sum = 0
    this.step = sampleRate / 16000
    this.stopped = false
    this.port.onmessage = event => {
      if (event.data !== 'finish' || this.stopped) return
      this.stopped = true
      this.send()
      this.port.postMessage(null)
    }
  }

  send() {
    if (!this.used) return
    const frame = this.frame.slice(0, this.used)
    this.port.postMessage(frame, [frame.buffer])
    this.used = 0
  }

  process(inputs) {
    if (this.stopped) return false
    const channels = inputs[0]
    if (!channels?.length) return true
    for (let i = 0; i < channels[0].length; i++) {
      const sample = channels.reduce((sum, channel) => sum + channel[i], 0) / channels.length
      let left = 1
      while (left > 1e-8) {
        const weight = Math.min(left, this.step - this.weight)
        this.weight += weight
        this.sum += sample * weight
        left -= weight
        if (this.weight >= this.step - 1e-8) {
          this.frame[this.used++] = Math.max(-1, Math.min(1, this.sum / this.step))
          this.sum = this.weight = 0
          if (this.used === this.frame.length) this.send()
        }
      }
    }
    return true
  }
}

registerProcessor('slimebot-speech-pcm', SpeechPcmProcessor)
