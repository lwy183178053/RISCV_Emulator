// 每 20 毫秒发送一次。单声道输入复制到左右声道，不接入本机扬声器。
class Capture extends AudioWorkletProcessor {
  constructor() {
    super();
    this.reset();
  }
  reset() {
    const packet = new ArrayBuffer(2 + 960 * 4);
    new Uint8Array(packet)[0] = 5;
    this.samples = new Int16Array(packet, 2);
    this.index = 0;
  }
  process(inputs) {
    const [left, right = left] = inputs[0];
    if (!left) return true;
    for (let i = 0; i < left.length; i++) {
      this.samples[this.index++] = Math.max(-32768, Math.min(32767, left[i]*32768));
      this.samples[this.index++] = Math.max(-32768, Math.min(32767, right[i]*32768));
      if (this.index === this.samples.length) {
        this.port.postMessage(this.samples.buffer, [this.samples.buffer]);
        this.reset();
      }
    }
    return true;
  }
}
registerProcessor('capture', Capture);
