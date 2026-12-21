'use strict';

const el = id => document.getElementById(id);
const video = el('video'), screenBox = el('screen'), speaker = el('speaker'), mic = el('mic');
const endpoint = new URL('stream', location.href);
endpoint.protocol = 'ws:';
const socket = new WebSocket(endpoint);
socket.binaryType = 'arraybuffer';
let touchscreen = false, contact = null, preferGL = true, contextLost = false;

function send(...bytes) {
  if (socket.readyState === WebSocket.OPEN) socket.send(new Uint8Array(bytes));
}

socket.onmessage = ({data}) => {
  if (typeof data === 'string') {
    const vm = JSON.parse(data);
    el('model').textContent = vm.model;
    document.title = vm.model + ' 控制台';
    el('status').className = 'online';
    el('status').textContent = '已连接';
    speaker.hidden = !vm.sound;
    mic.hidden = !vm.microphone;
    touchscreen = vm.touchscreen;
    preferGL = vm.renderer !== 'canvas2d';
    video.classList.toggle('touchscreen', touchscreen);
    if (touchscreen) el('gesture').textContent = '单指或鼠标左键点按、拖动';
    el('message').textContent = vm.screen ? '等待虚拟机输出画面' : '仅连接了声卡，点击声音开始收听';
    if (vm.sound) el('info').textContent = '48 kHz · Stereo';
    return;
  }
  const type = new Uint8Array(data)[0];
  if (type === 1) {
    requestAnimationFrame(() => {
      if (contextLost || socket.readyState !== WebSocket.OPEN) return;
      drawFrame(data);
      send(1); // 下一帧就绪，后台标签页不会积压图像
    });
  } else if (type === 2 && output) {
    play(new Int16Array(data, 2));
  }
};

socket.onclose = () => {
  stopMic();
  if (audio) audio.close();
  if (document.fullscreenElement) document.exitFullscreen();
  video.hidden = el('hint').hidden = document.querySelector('nav').hidden = true;
  el('status').className = 'offline';
  el('status').textContent = '已断开';
  el('waiting').hidden = el('retry').hidden = false;
  el('message').textContent = '与虚拟机的连接已结束';
};
el('retry').onclick = () => location.reload();

// 图形驱动重置会丢失纹理，恢复后即使客机画面静止也要重新取一整帧。
video.addEventListener('webglcontextlost', event => {
  if (socket.readyState !== WebSocket.OPEN) return;
  event.preventDefault();
  contextLost = true;
  video.blur();
  video.hidden = true;
  el('waiting').hidden = el('retry').hidden = false;
  el('message').textContent = '正在恢复画面，虚拟机仍在运行';
});
video.addEventListener('webglcontextrestored', () => {
  if (socket.readyState !== WebSocket.OPEN) return;
  contextLost = false;
  paint = null;
  el('retry').hidden = true;
  send(7);
});

// 浏览器直接接收 RGBA 像素。WebGL 只更新变化的行，不能使用 WebGL 时走 Canvas 2D。
function renderer() {
  const gl = preferGL && video.getContext('webgl2', {alpha: false, antialias: false});
  el('info').title = gl ? 'WebGL 2' : 'Canvas 2D';
  if (!gl) {
    const ctx = video.getContext('2d', {alpha: false});
    return (pixels, y, h) => ctx.putImageData(new ImageData(pixels, video.width, h), 0, y);
  }
  const program = gl.createProgram();
  function shader(type, source) {
    const s = gl.createShader(type);
    gl.shaderSource(s, '#version 300 es\n' + source);
    gl.compileShader(s);
    gl.attachShader(program, s);
    gl.deleteShader(s);
  }
  shader(gl.VERTEX_SHADER, 'out vec2 uv; void main() {' +
    'vec2 p = vec2((gl_VertexID << 1) & 2, gl_VertexID & 2);' +
    'uv = vec2(p.x, 1.0-p.y); gl_Position = vec4(p*2.0-1.0, 0, 1); }');
  shader(gl.FRAGMENT_SHADER, 'precision highp float; uniform sampler2D tex; in vec2 uv; out vec4 col;' +
    'void main() { col = vec4(texture(tex, uv).rgb, 1.0); }');
  gl.linkProgram(program);
  gl.useProgram(program);
  gl.bindTexture(gl.TEXTURE_2D, gl.createTexture());
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.NEAREST);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.NEAREST);
  return (pixels, y, h, resized) => {
    if (resized) {
      gl.viewport(0, 0, video.width, video.height);
      gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, video.width, video.height, 0, gl.RGBA, gl.UNSIGNED_BYTE, null);
    }
    gl.texSubImage2D(gl.TEXTURE_2D, 0, 0, y, video.width, h, gl.RGBA, gl.UNSIGNED_BYTE, pixels);
    gl.drawArrays(gl.TRIANGLES, 0, 3);
  };
}

let paint;
function drawFrame(data) {
  const meta = new DataView(data);
  const w = meta.getUint16(1, true), h = meta.getUint16(3, true), y = meta.getUint16(5, true);
  const resized = !paint || video.width !== w || video.height !== h;
  if (resized) {
    video.width = w;
    video.height = h;
    el('waiting').hidden = true;
    video.hidden = el('hint').hidden = el('scale').hidden = false;
    el('full').hidden = !document.fullscreenEnabled;
    el('info').textContent = w + ' × ' + h;
    resize();
  }
  if (!paint) paint = renderer();
  const pixels = new Uint8ClampedArray(data, 7);
  paint(pixels, y, pixels.length / (4*w), resized);
}

function resize() {
  const scale = Number(el('scale').value) || Math.min(screenBox.clientWidth / video.width, screenBox.clientHeight / video.height);
  video.style.width = Math.floor(video.width * scale) + 'px';
  video.style.height = Math.floor(video.height * scale) + 'px';
}
new ResizeObserver(resize).observe(screenBox);
el('scale').onchange = resize;
el('full').onclick = async () => {
  await screenBox.requestFullscreen();
  video.focus();
};

// 按物理键位置映射 Linux evdev，重复按键由客机处理。
const keys = new Map();
function row(start, list) {
  list.split(' ').forEach((key, i) => keys.set(key, start + i));
}
row(1, 'Escape Digit1 Digit2 Digit3 Digit4 Digit5 Digit6 Digit7 Digit8 Digit9 Digit0 Minus Equal Backspace');
row(15, 'Tab KeyQ KeyW KeyE KeyR KeyT KeyY KeyU KeyI KeyO KeyP BracketLeft BracketRight Enter');
row(29, 'ControlLeft KeyA KeyS KeyD KeyF KeyG KeyH KeyJ KeyK KeyL Semicolon Quote Backquote');
row(42, 'ShiftLeft Backslash KeyZ KeyX KeyC KeyV KeyB KeyN KeyM Comma Period Slash ShiftRight');
row(55, 'NumpadMultiply AltLeft Space CapsLock F1 F2 F3 F4 F5 F6 F7 F8 F9 F10 NumLock ScrollLock');
row(71, 'Numpad7 Numpad8 Numpad9 NumpadSubtract Numpad4 Numpad5 Numpad6 NumpadAdd Numpad1 Numpad2 Numpad3 Numpad0 NumpadDecimal');
row(86, 'IntlBackslash F11 F12 IntlRo');
row(96, 'NumpadEnter ControlRight NumpadDivide PrintScreen AltRight');
row(102, 'Home ArrowUp PageUp ArrowLeft ArrowRight End ArrowDown PageDown Insert Delete');
row(113, 'AudioVolumeMute AudioVolumeDown AudioVolumeUp');
row(119, 'Pause');
row(121, 'NumpadComma Lang1 Lang2 IntlYen MetaLeft MetaRight ContextMenu');

function key(event) {
  if (document.fullscreenElement && event.code === 'Escape') return;
  event.preventDefault();
  if (event.ctrlKey && event.altKey && event.code === 'KeyG') {
    video.blur();
    if (document.fullscreenElement) document.exitFullscreen();
    return;
  }
  const code = keys.get(event.code);
  if (code && !event.repeat) send(2, code, event.type === 'keydown');
}
video.onkeydown = video.onkeyup = key;
function release() {
  contact = null;
  send(4);
}
video.onblur = window.onblur = release;
video.oncontextmenu = event => event.preventDefault();

function pointer(event) {
  if (document.activeElement !== video || (touchscreen && contact !== event.pointerId)) return;
  const r = video.getBoundingClientRect();
  const axis = x => Math.max(0, Math.min(32767, Math.round(x * 32767)));
  const x = axis((event.clientX - r.left) / r.width), y = axis((event.clientY - r.top) / r.height);
  const buttons = touchscreen ? event.buttons & 1 : event.buttons & 31;
  send(3, x, x >> 8, y, y >> 8, buttons, Math.sign(event.deltaX || 0), -Math.sign(event.deltaY || 0));
  if (event.type === 'pointerup') contact = null;
}
video.onpointerdown = event => {
  if (touchscreen) {
    if (!event.isPrimary || event.button !== 0 || contact !== null) return;
    contact = event.pointerId;
  }
  video.focus({preventScroll: true});
  video.setPointerCapture(event.pointerId);
  pointer(event);
};
video.onpointermove = video.onpointerup = pointer;
video.onpointercancel = event => {
  if (!touchscreen || contact === event.pointerId) release();
};
video.onlostpointercapture = event => {
  if (contact === event.pointerId) release();
};
video.onwheel = event => {
  if (!touchscreen && document.activeElement === video) {
    event.preventDefault();
    pointer(event);
  }
};

// 浏览器的音频上下文仅由本机用户点击开启。播放和采集分别控制。
let audio, output, start = 0, stream, source, node, loaded;
async function enableAudio() {
  if (!audio) audio = new AudioContext({sampleRate: 48000, latencyHint: 'interactive'});
  await audio.resume();
}
function audioState() {
  speaker.setAttribute('aria-pressed', !!output);
  mic.setAttribute('aria-pressed', !!stream);
  send(6, !!output, !!stream);
}
speaker.onclick = async () => {
  if (output) {
    output.disconnect();
    output = null;
  } else {
    try {
      await enableAudio();
      output = audio.createGain();
      output.connect(audio.destination);
      start = 0;
      el('notice').textContent = '';
    } catch {
      el('notice').textContent = '无法启用音频输出';
    }
  }
  audioState();
};
function play(pcm) {
  if (start > audio.currentTime + 0.25) return;
  const buffer = audio.createBuffer(2, pcm.length/2, 48000);
  for (let channel = 0; channel < 2; channel++) {
    const samples = buffer.getChannelData(channel);
    for (let i = 0; i < samples.length; i++) samples[i] = pcm[2*i + channel] / 32768;
  }
  const next = audio.createBufferSource();
  next.buffer = buffer;
  next.connect(output);
  start = Math.max(start, audio.currentTime + 0.02);
  next.start(start);
  start += buffer.duration;
}

function stopMic() {
  if (stream) stream.getTracks().forEach(track => track.stop());
  if (source) source.disconnect();
  if (node) node.port.close();
  node = source = stream = null;
  audioState();
}
mic.onclick = async () => {
  if (stream) return stopMic();
  mic.disabled = true;
  try {
    await enableAudio();
    if (!loaded) {
      await audio.audioWorklet.addModule('microphone.js');
      loaded = true;
    }
    stream = await navigator.mediaDevices.getUserMedia({audio: true});
    if (socket.readyState !== WebSocket.OPEN || document.hidden) return stopMic();
    stream.getAudioTracks()[0].onended = stopMic;
    source = audio.createMediaStreamSource(stream);
    node = new AudioWorkletNode(audio, 'capture', {numberOfOutputs: 0});
    node.port.onmessage = e => {
      if (stream && socket.readyState === WebSocket.OPEN && socket.bufferedAmount < 16384) socket.send(e.data);
    };
    source.connect(node);
    el('notice').textContent = '';
    audioState();
  } catch {
    stopMic();
    el('notice').textContent = '麦克风未启用，请检查设备和浏览器权限';
  } finally {
    mic.disabled = false;
  }
};
document.onvisibilitychange = () => {
  if (document.hidden) {
    release();
    stopMic();
  }
};
window.onpagehide = () => {
  stopMic();
  socket.close();
};
