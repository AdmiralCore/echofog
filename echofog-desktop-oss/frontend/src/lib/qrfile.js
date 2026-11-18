import { Html5Qrcode } from 'html5-qrcode';

/** The text of the QR code in a picture file (a screenshot or a photo): no camera. Rejects when there is no code. */
export async function decodeQrFile(file) {
  const host = document.createElement('div');
  host.id = 'qr-file-host';
  host.style.display = 'none';
  document.body.appendChild(host);
  const reader = new Html5Qrcode('qr-file-host');
  try {
    return await reader.scanFile(file, false);
  } finally {
    try { reader.clear(); } catch (_) { /* nothing to clear */ }
    host.remove();
  }
}
