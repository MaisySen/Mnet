// The units the server sends, decoded: H.264 through the browser's VideoDecoder
// and JPEG pictures. What comes out goes to picture.show, which takes it over
// and closes it. screen.test.mjs runs this alone, with a decoder of its own.
import {codecOf} from './input.js';

// The page calls watch this often.
export const WATCH_MS = 500;
// A decoder without progress for this many calls in a row has failed: two
// seconds. Calls and not time, or a page that was held up itself would take
// its own delay for the decoder's.
const STUCK = 5;

// Decoding. Each unit is confirmed once the decoder has taken it, so that the
// server can tell when this page falls behind and drops what would only wait.
export class Screen {
  constructor(picture, say) {
    this.picture = picture;
    this.say = say;
    this.decoder = null;
    this.setup = ''; // the parameter set the decoder was made for
    this.needKey = true;
    this.fed = []; // units in the decoder's queue
    this.drawFrom = 0; // video before this unit is under a still
    this.failures = 0; // in a row, with nothing decoded in between
    this.owed = 0; // units taken since something came out
    this.untaken = 0; // calls of watch since the decoder took a unit
    this.unseen = 0; // and since something came out
    this.still = null; // the next picture to decode
    this.busy = false;
    this.told = false; // the server knows that there was a picture
  }

  // Hands a picture over to be drawn. The server ends a session without one,
  // and units that it sent and this page confirmed are none yet. Not told by
  // what draws: a page behind another tab draws nothing.
  show(image, width, height) {
    this.picture.show(image, width, height);
    if (this.told) return;
    this.told = true;
    this.say({t: 'shown'});
  }

  video(seq, key, data) {
    if (key) {
      const found = codecOf(data);
      if (found && (!this.decoder || found.sps !== this.setup)) this.configure(found);
      this.needKey = !this.decoder;
      if (this.drawFrom === Infinity) this.drawFrom = seq;
    }
    if (this.needKey) {
      this.say({t: 'ack', seq});
      return;
    }
    try {
      // The time only has to grow; it brings the unit's number back.
      this.decoder.decode(new EncodedVideoChunk({type: key ? 'key' : 'delta', timestamp: seq * 1000, data}));
    } catch {
      this.say({t: 'ack', seq});
      this.failed();
      return;
    }
    this.fed.push(seq);
    this.owed++;
    this.confirm();
  }

  configure({codec, sps}) {
    const config = {codec, optimizeForLatency: true};
    // A decoder that failed twice may be the graphics card's: try without it.
    if (this.failures >= 2) config.hardwareAcceleration = 'prefer-software';
    try {
      if (!this.decoder) {
        const decoder = new VideoDecoder({
          output: frame => this.decoded(decoder, frame),
          error: () => { if (decoder === this.decoder) this.failed(); },
        });
        decoder.addEventListener('dequeue', () => { if (decoder === this.decoder) this.confirm(); });
        this.decoder = decoder;
      }
      this.decoder.configure(config);
      this.setup = sps;
    } catch {
      this.failed();
    }
  }

  decoded(decoder, frame) {
    if (decoder !== this.decoder) {
      frame.close();
      return;
    }
    this.failures = this.owed = this.unseen = 0;
    // A still shows until the next keyframe.
    if (frame.timestamp / 1000 < this.drawFrom) frame.close();
    else this.show(frame, frame.displayWidth, frame.displayHeight);
  }

  confirm() {
    const taken = this.fed.splice(0, this.fed.length - this.decoder.decodeQueueSize);
    if (!taken.length) return;
    this.untaken = 0;
    this.say({t: 'ack', seq: taken.at(-1)});
  }

  drop() {
    try { if (this.decoder?.state !== 'closed') this.decoder?.close(); } catch { /* closed by itself */ }
    this.decoder = null;
    this.setup = '';
    this.needKey = true;
    this.owed = this.untaken = this.unseen = 0;
    if (this.fed.length) this.say({t: 'ack', seq: this.fed.at(-1)});
    this.fed = [];
  }

  // The decoder lost the picture: a new one starts at the next keyframe.
  failed() {
    this.drop();
    this.failures++;
    this.say({t: this.failures > 4 ? 'nodecode' : 'key'});
  }

  // A decoder that takes nothing has failed too: the server sends no more
  // until something is confirmed, so nothing else would ever tell. So has one
  // that takes units and gives nothing back.
  watch() {
    if (this.fed.length && ++this.untaken >= STUCK || this.owed >= 5 && ++this.unseen >= STUCK) this.failed();
  }

  async image(seq, data) {
    if (this.still) this.say({t: 'ack', seq: this.still.seq}); // never decoded: a newer one is here
    this.still = {seq, data};
    this.drawFrom = Infinity;
    if (this.busy) return;
    this.busy = true;
    while (this.still) {
      const now = this.still;
      this.still = null;
      const bitmap = await createImageBitmap(new Blob([now.data], {type: 'image/jpeg'})).catch(() => null);
      this.say({t: 'ack', seq: now.seq});
      // Video may have gone on from a keyframe meanwhile.
      if (bitmap && this.drawFrom === Infinity) this.show(bitmap, bitmap.width, bitmap.height);
      else bitmap?.close();
    }
    this.busy = false;
  }
}
