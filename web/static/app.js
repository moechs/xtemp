(() => {
  'use strict';

  const ACCEPTANCE_STRING = 'ACCEPT';
  const AUTH_KEY = 'xtemp.terms.accepted';
  const UPLOAD_ENDPOINT = '/upload';
  const CONFIG_ENDPOINT = '/config/max_upload_size';
  const RETENTION_POLICY_ENDPOINT = '/config/retention_policy';
  const TOAST_DURATION = 4000;
  const CONFIG_FETCH_TIMEOUT_MS = 8000;
  const LANGUAGE_STORAGE_KEY = 'xtemp-language';
  const CIRCLE_RADIUS = 94;
  const CIRCLE_CIRCUMFERENCE = 2 * Math.PI * CIRCLE_RADIUS;

  const MESSAGES = {
    en: {
      pageTitle: 'XTemp File Hub',
      languageLabel: 'Language',
      termsTitle: 'Terms of Service Acceptance',
      termsIntro: 'Important Notice:',
      termsPublic: '1. This file-sharing service is a public platform. Anyone with the link can access your data.',
      termsDelete: '3. You can delete your uploaded file at any time using a DELETE request or the delete button.',
      termsAgreeHint: 'By clicking the button below, you agree to these terms.',
      agreeButton: 'I Understand and Agree',
      uploadAria: 'Select or drop a file to upload',
      dropTitle: 'Drag & Drop File Here or Click to Select',
      maxSizeLoading: 'All file types supported. Max size: loading...',
      maxSizeValue: 'All file types supported. Max size: {size}',
      maxSizeUnknown: 'All file types supported. Max size: unknown (server config unavailable)',
      commandTitle: 'Command Line Interface',
      curlOnceDesc: 'Upload once: the link becomes invalid after the first download.',
      curlKeepDesc: 'Keep for one day: uploads are kept for about 24 hours (subject to the server retention policy).',
      removeFile: 'Remove File',
      chooseFile: 'Choose File',
      startUpload: 'Start Upload',
      uploading: 'Uploading...',
      cancelUpload: 'Cancel Upload',
      uploadTimeout: 'Upload timed out. The server stopped receiving data.',
      uploadProgressLabel: 'Upload progress',
      processingUpload: 'Processing on server...',
      uploadInterrupted: 'Upload interrupted. You can retry with the same file.',
      retryUpload: 'Retry Upload',
      retryIn: 'Retry in {seconds}s',
      discardUpload: 'Discard',
      serverBusy: 'The server is handling too many uploads. Please retry in a moment.',
      transferSpeed: 'Transfer Speed:',
      downloadButton: 'Download File',
      copyLinkButton: 'Copy Link',
      deleteButton: 'Delete File',
      backToHomeButton: 'Return to Home',
      footerTagline: 'Efficient file transfer & sharing',
      retentionDefault: 'Uploaded files are retained according to the server policy.',
      retentionDynamic: 'Uploaded files are retained for approximately {duration}, then automatically removed.',
      configLoadFailed: 'Failed to load server configuration.',
      noDownloadLink: 'No download link available.',
      noDownloadLinkCopy: 'No download link available to copy.',
      noDeleteUrl: 'No delete URL available.',
      selectFileFirst: 'Please select a file to upload first.',
      fileTooLarge: 'File size exceeds limit ({size} > {max})',
      fileTooLargeToast: 'File size exceeds the limit.',
      responseFormatError: 'Server response format error.',
      httpStatusError: 'Request failed (status {status}).',
      fileNotFound: 'The file no longer exists or was already deleted.',
      networkError: 'Network request failed. Check your connection and try again.',
      noValidLink: 'Server did not return a valid download link.',
      uploadSuccess: 'File uploaded successfully!',
      uploadFailed: 'Upload failed.',
      resultFile: 'File: {name}',
      uploadedFile: 'Uploaded file',
      linkExpiresAt: 'Link expires at: {expires}',
      qrAlt: 'QR code for download',
      qrCaption: 'Scan to download',
      selectedFileSize: 'Size: {size}',
      linkCopied: 'Download link copied to clipboard.',
      copyFailed: 'Copy failed; please copy manually.',
      deleteConfirm: 'Delete this share? This cannot be undone.',
      deleteDialogTitle: 'Delete file?',
      deleteDialogDesc: 'The share link stops working immediately and the file cannot be recovered.',
      deleteDialogCancel: 'Cancel',
      deleteDialogConfirm: 'Delete',
      deleteSuccess: 'File deleted successfully.',
      fileRemoved: 'File removed from queue.',
      termsAccepted: 'Terms accepted. Service activated.',
      uploadAborted: 'Upload aborted.',
    },
    zh: {
      pageTitle: 'XTemp File Hub',
      languageLabel: '语言',
      termsTitle: '服务条款确认',
      termsIntro: '重要提示：',
      termsPublic: '1. 本文件分享服务为公开平台，任何获得链接的人都可以访问您上传的数据。',
      termsDelete: '3. 您可以随时通过 DELETE 请求或删除按钮删除已上传的文件。',
      termsAgreeHint: '点击下方按钮即表示您同意以上条款。',
      agreeButton: '我已了解并同意',
      uploadAria: '选择或拖拽文件上传',
      dropTitle: '拖拽文件到此处或点击选择',
      maxSizeLoading: '支持所有文件类型。最大大小：加载中...',
      maxSizeValue: '支持所有文件类型。最大大小：{size}',
      maxSizeUnknown: '支持所有文件类型。最大大小：未知（服务器配置不可用）',
      commandTitle: '命令行用法',
      curlOnceDesc: '单次上传：文件在首次下载后链接即失效。',
      curlKeepDesc: '临时保存一天：文件默认保留约 24 小时（以服务端保留策略为准）。',
      removeFile: '移除文件',
      chooseFile: '选择文件',
      startUpload: '开始上传',
      uploading: '上传中...',
      cancelUpload: '取消上传',
      uploadTimeout: '上传超时，服务器已停止接收数据。',
      uploadProgressLabel: '上传进度',
      processingUpload: '服务器处理中...',
      uploadInterrupted: '上传已中断，可使用同一文件重试。',
      retryUpload: '重试上传',
      retryIn: '{seconds} 秒后可重试',
      discardUpload: '放弃上传',
      serverBusy: '服务器当前上传任务过多，请稍后重试。',
      transferSpeed: '传输速度：',
      downloadButton: '下载文件',
      copyLinkButton: '复制链接',
      deleteButton: '删除文件',
      backToHomeButton: '返回首页',
      footerTagline: '高效的文件传输与分享',
      retentionDefault: '上传的文件将按照服务器策略保留。',
      retentionDynamic: '上传的文件将保留约 {duration}，之后自动删除。',
      configLoadFailed: '加载服务器配置失败。',
      noDownloadLink: '没有可用的下载链接。',
      noDownloadLinkCopy: '没有可复制的下载链接。',
      noDeleteUrl: '没有可用的删除链接。',
      selectFileFirst: '请先选择要上传的文件。',
      fileTooLarge: '文件大小超出限制（{size} > {max}）',
      fileTooLargeToast: '文件大小超出限制。',
      responseFormatError: '服务器响应格式错误。',
      httpStatusError: '请求失败（状态码 {status}）。',
      fileNotFound: '文件不存在或已被删除。',
      networkError: '网络请求失败，请检查网络连接后重试。',
      noValidLink: '服务器未返回有效的下载链接。',
      uploadSuccess: '文件上传成功！',
      uploadFailed: '上传失败。',
      resultFile: '文件：{name}',
      uploadedFile: '已上传文件',
      linkExpiresAt: '链接过期时间：{expires}',
      qrAlt: '下载二维码',
      qrCaption: '扫码下载',
      selectedFileSize: '大小：{size}',
      linkCopied: '下载链接已复制到剪贴板。',
      copyFailed: '复制失败，请手动复制。',
      deleteConfirm: '确认删除此分享？此操作无法撤销。',
      deleteDialogTitle: '确认删除文件？',
      deleteDialogDesc: '删除后分享链接立即失效，文件无法恢复。',
      deleteDialogCancel: '取消',
      deleteDialogConfirm: '删除',
      deleteSuccess: '文件删除成功。',
      fileRemoved: '已从待上传队列移除文件。',
      termsAccepted: '已同意服务条款，服务已激活。',
      uploadAborted: '上传已中止。',
    },
  };

  const FILE_SIZE_UNITS = {
    en: ['Bytes', 'KB', 'MB', 'GB', 'TB'],
    zh: ['字节', 'KB', 'MB', 'GB', 'TB'],
  };

  let locale = 'en';

  function detectLocale() {
    if (typeof navigator === 'undefined') return 'en';
    const languages = [navigator.language].concat(
      Array.isArray(navigator.languages) ? navigator.languages : []
    );
    for (const raw of languages) {
      const code = String(raw || '').toLowerCase();
      if (code.startsWith('zh')) return 'zh';
      if (code.startsWith('en')) return 'en';
    }
    return 'en';
  }

  function loadInitialLocale() {
    try {
      const saved = localStorage.getItem(LANGUAGE_STORAGE_KEY);
      if (saved === 'zh' || saved === 'en') return saved;
    } catch (err) {
      /* localStorage may be unavailable */
    }
    return detectLocale();
  }

  function t(key, params) {
    const table = MESSAGES[locale] || MESSAGES.en;
    let template = table[key];
    if (template === undefined) template = MESSAGES.en[key];
    if (template === undefined) template = key;
    if (!params) return template;
    return template.replace(/\{(\w+)\}/g, (_, name) => (
      params[name] !== undefined ? String(params[name]) : ''
    ));
  }

  function applyTranslations() {
    document.documentElement.lang = locale === 'zh' ? 'zh-CN' : 'en';
    document.querySelectorAll('[data-i18n]').forEach((node) => {
      node.textContent = t(node.dataset.i18n);
    });
    document.querySelectorAll('[data-i18n-placeholder]').forEach((node) => {
      node.setAttribute('placeholder', t(node.dataset.i18nPlaceholder));
    });
    document.querySelectorAll('[data-i18n-aria-label]').forEach((node) => {
      node.setAttribute('aria-label', t(node.dataset.i18nAriaLabel));
    });
    document.querySelectorAll('[data-i18n-alt]').forEach((node) => {
      node.setAttribute('alt', t(node.dataset.i18nAlt));
    });
  }

  function updateLanguageButtons() {
    document.querySelectorAll('.lang-btn').forEach((btn) => {
      const active = btn.dataset.lang === locale;
      btn.classList.toggle('active', active);
      btn.setAttribute('aria-pressed', active ? 'true' : 'false');
    });
  }

  function refreshDynamicTexts() {
    if (state.maxSizeStatus === 'loaded' && state.maxFileSize > 0) {
      el.maxSizeMessage.textContent = t('maxSizeValue', { size: formatFileSize(state.maxFileSize) });
    } else if (state.maxSizeStatus === 'failed') {
      el.maxSizeMessage.textContent = t('maxSizeUnknown');
    } else {
      el.maxSizeMessage.textContent = t('maxSizeLoading');
    }
    if (state.retentionSeconds !== null) {
      el.retentionPolicyMessage.textContent = t('retentionDynamic', {
        duration: formatRetentionDuration(state.retentionSeconds),
      });
    } else {
      el.retentionPolicyMessage.textContent = t('retentionDefault');
    }
    if (state.selectedFile) {
      el.selectedFileName.textContent = t('resultFile', { name: state.selectedFile.name });
      el.selectedFileSize.textContent = t('selectedFileSize', { size: formatFileSize(state.selectedFile.size) });
    }
    if (state.lastSizeErrorFile) {
      el.sizeError.textContent = t('fileTooLarge', {
        size: formatFileSize(state.lastSizeErrorFile.size),
        max: formatFileSize(state.maxFileSize),
      });
    }
    if (state.resultVisible) {
      el.resultFilename.textContent = t('resultFile', {
        name: state.resultFilename || t('uploadedFile'),
      });
    }
    if (state.resultSize > 0) {
      el.resultSize.textContent = t('selectedFileSize', { size: formatFileSize(state.resultSize) });
    }
    if (state.resultExpiresAt) {
      el.resultExpiry.textContent = t('linkExpiresAt', { expires: formatTimestamp(state.resultExpiresAt) });
    }
    syncUploadButton();
    if (state.phase === 'processing') {
      el.progressStatus.textContent = t('processingUpload');
      el.progressCircle.setAttribute('aria-valuetext', t('processingUpload'));
    }
    if (!el.retryUploadButton.classList.contains('hidden') && !state.retryTimer) {
      el.retryUploadButton.textContent = t('retryUpload');
    }
    if (state.phase === 'failed') {
      el.cancelUploadButton.textContent = t('discardUpload');
    }
  }

  function setLocale(next) {
    if (next !== 'zh' && next !== 'en') return;
    locale = next;
    try {
      localStorage.setItem(LANGUAGE_STORAGE_KEY, locale);
    } catch (err) {
      /* localStorage may be unavailable */
    }
    applyTranslations();
    updateLanguageButtons();
    refreshDynamicTexts();
  }

  const el = {
    acceptanceSection: document.getElementById('acceptanceSection'),
    confirmAcceptanceBtn: document.getElementById('confirmAcceptanceBtn'),
    uploadSection: document.getElementById('uploadSection'),
    uploadArea: document.getElementById('uploadArea'),
    uploadPrompt: document.getElementById('uploadPrompt'),
    fileInput: document.getElementById('fileInput'),
    uploadButton: document.getElementById('uploadButton'),
    progressContainer: document.getElementById('progressContainer'),
    progressCircle: document.getElementById('progressCircle'),
    progressBar: document.getElementById('progressBar'),
    progressText: document.getElementById('progressText'),
    progressStatus: document.getElementById('progressStatus'),
    cancelUploadButton: document.getElementById('cancelUploadButton'),
    retryUploadButton: document.getElementById('retryUploadButton'),
    speedRow: document.getElementById('speedRow'),
    speedInfo: document.getElementById('speedInfo'),
    resultContainer: document.getElementById('resultContainer'),
    resultFilename: document.getElementById('resultFilename'),
    resultSize: document.getElementById('resultSize'),
    resultExpiry: document.getElementById('resultExpiry'),
    qrPanel: document.getElementById('qrPanel'),
    qrImage: document.getElementById('qrImage'),
    downloadButton: document.getElementById('downloadButton'),
    copyLinkButton: document.getElementById('copyLinkButton'),
    deleteButton: document.getElementById('deleteButton'),
    backToHomeButton: document.getElementById('backToHomeButton'),
    toast: document.getElementById('toast'),
    selectedFileContainer: document.getElementById('selectedFileContainer'),
    selectedFileName: document.getElementById('selectedFileName'),
    selectedFileSize: document.getElementById('selectedFileSize'),
    removeFileBtn: document.getElementById('removeFileBtn'),
    curlCommand1: document.getElementById('curlCommand1'),
    curlCommand2: document.getElementById('curlCommand2'),
    sizeError: document.getElementById('sizeError'),
    maxSizeMessage: document.getElementById('maxSizeMessage'),
    serverYear: document.getElementById('serverYear'),
    retentionPolicyMessage: document.getElementById('retentionPolicyMessage'),
    deleteDialog: document.getElementById('deleteDialog'),
    deleteDialogCancel: document.getElementById('deleteDialogCancel'),
    deleteDialogConfirm: document.getElementById('deleteDialogConfirm'),
  };

  const state = {
    selectedFile: null,
    maxFileSize: 0,
    maxSizeStatus: 'loading',
    configLoading: false,
    retentionSeconds: null,
    uploadTimeoutMs: 0,
    lastSizeErrorFile: null,
    resultVisible: false,
    resultFilename: '',
    resultSize: 0,
    resultExpiresAt: '',
    qrUrl: null,
    uploadStartTime: 0,
    fileDownloadUrl: null,
    fileDeleteUrl: null,
    toastTimeout: null,
    isAuthenticated: false,
    currentSection: null,
    xhr: null,
    phase: 'idle',
    retryTimer: null,
    dialogResolver: null,
  };

  function fileTooLargeMessage() {
    if (state.selectedFile && state.maxFileSize > 0) {
      return t('fileTooLarge', {
        size: formatFileSize(state.selectedFile.size),
        max: formatFileSize(state.maxFileSize),
      });
    }
    return t('fileTooLargeToast');
  }

  function httpErrorMessage(status) {
    if (status === 404) return t('fileNotFound');
    return t('httpStatusError', { status });
  }

  function showToast(message, type) {
    el.toast.className = 'toast';
    void el.toast.offsetWidth;
    el.toast.textContent = message;
    el.toast.classList.add('show', type || 'info');
    if (state.toastTimeout) clearTimeout(state.toastTimeout);
    state.toastTimeout = setTimeout(() => {
      el.toast.classList.remove('show');
      state.toastTimeout = null;
    }, TOAST_DURATION);
  }

  function showSection(section, focusTarget) {
    [el.acceptanceSection, el.uploadSection, el.progressContainer, el.resultContainer].forEach((s) => {
      if (!s) return;
      if (s === section) {
        const wasVisible = s.classList.contains('section-visible') && !s.classList.contains('hidden');
        s.classList.remove('hidden');
        if (!wasVisible) s.classList.add('section-visible');
      } else {
        s.classList.remove('section-visible');
        s.classList.add('hidden');
      }
    });
    state.currentSection = section;
    if (focusTarget && typeof focusTarget.focus === 'function') {
      focusTarget.focus({ preventScroll: true });
    }
  }

  function formatFileSize(bytes) {
    const units = FILE_SIZE_UNITS[locale] || FILE_SIZE_UNITS.en;
    if (!bytes) return `0 ${units[0]}`;
    const k = 1024;
    const i = Math.min(units.length - 1, Math.floor(Math.log(bytes) / Math.log(k)));
    return `${parseFloat((bytes / Math.pow(k, i)).toFixed(2))} ${units[i]}`;
  }

  // The API returns RFC3339 timestamps; render them in the reader's locale.
  function formatTimestamp(value) {
    if (!value) return '';
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return value;
    return date.toLocaleString(locale === 'zh' ? 'zh-CN' : 'en-US', {
      dateStyle: 'medium',
      timeStyle: 'short',
    });
  }

  function formatRetentionDuration(seconds) {
    if (seconds >= 3600) {
      const hours = Math.max(1, Math.round(seconds / 3600));
      if (locale === 'zh') return `${hours} 小时`;
      return `${hours} hour${hours === 1 ? '' : 's'}`;
    }
    const minutes = Math.max(1, Math.round(seconds / 60));
    if (locale === 'zh') return `${minutes} 分钟`;
    return `${minutes} minute${minutes === 1 ? '' : 's'}`;
  }

  function updateCurlCommands() {
    const base = window.location.origin;
    const uploadPath = el.curlCommand2.dataset.endpoint || '/upload/';
    el.curlCommand1.textContent = `curl -T example.txt ${base}`;
    el.curlCommand2.textContent = `curl -T example.txt ${base}${uploadPath}`;
  }

  function makeUrlAbsolute(url) {
    if (!url) return url;
    if (url.startsWith('/') && !url.startsWith('//')) return window.location.origin + url;
    if (url.startsWith('//')) return window.location.protocol + url;
    return url;
  }

  function initProgressCircle() {
    el.progressBar.setAttribute('stroke-dasharray', String(CIRCLE_CIRCUMFERENCE));
    el.progressBar.setAttribute('stroke-dashoffset', String(CIRCLE_CIRCUMFERENCE));
    el.progressBar.classList.remove('completed', 'processing');
    el.progressCircle.classList.remove('processing');
    el.progressCircle.setAttribute('aria-valuenow', '0');
    el.progressCircle.setAttribute('aria-valuetext', '0%');
    el.progressText.textContent = '0%';
    el.speedInfo.textContent = '0 KB/s';
    el.progressStatus.classList.add('hidden');
    el.progressStatus.textContent = '';
    el.speedRow.classList.remove('hidden');
    el.cancelUploadButton.classList.remove('hidden');
    el.cancelUploadButton.disabled = false;
    el.cancelUploadButton.textContent = t('cancelUpload');
    el.retryUploadButton.classList.add('hidden');
    el.retryUploadButton.disabled = false;
    el.retryUploadButton.textContent = t('retryUpload');
    clearRetryTimer();
  }

  function updateProgress(percent) {
    const progress = Math.min(100, Math.max(0, percent));
    const dashOffset = CIRCLE_CIRCUMFERENCE - (CIRCLE_CIRCUMFERENCE * progress) / 100;
    el.progressBar.setAttribute('stroke-dashoffset', String(dashOffset));
    const rounded = Math.round(progress);
    el.progressText.textContent = `${rounded}%`;
    el.progressCircle.setAttribute('aria-valuenow', String(rounded));
    if (state.phase !== 'processing') {
      el.progressCircle.setAttribute('aria-valuetext', `${rounded}%`);
    }
    el.progressBar.classList.toggle('completed', progress >= 100);
  }

  function setUploadPhase(phase) {
    state.phase = phase;
    const processing = phase === 'processing';
    el.progressBar.classList.toggle('processing', processing);
    el.progressCircle.classList.toggle('processing', processing);
    if (processing) {
      updateProgress(100);
      el.progressCircle.setAttribute('aria-valuetext', t('processingUpload'));
      el.progressStatus.textContent = t('processingUpload');
      el.progressStatus.classList.remove('hidden');
      el.speedRow.classList.add('hidden');
      el.cancelUploadButton.classList.add('hidden');
      el.cancelUploadButton.disabled = true;
      el.cancelUploadButton.textContent = t('cancelUpload');
      el.retryUploadButton.classList.add('hidden');
      return;
    }
    if (phase === 'uploading') {
      el.progressStatus.classList.add('hidden');
      el.speedRow.classList.remove('hidden');
      el.cancelUploadButton.classList.remove('hidden');
      el.cancelUploadButton.disabled = false;
      el.cancelUploadButton.textContent = t('cancelUpload');
      el.retryUploadButton.classList.add('hidden');
    }
  }

  function clearRetryTimer() {
    if (state.retryTimer) {
      clearInterval(state.retryTimer);
      state.retryTimer = null;
    }
  }

  function showRetryButton(waitSeconds) {
    el.retryUploadButton.classList.remove('hidden');
    el.retryUploadButton.disabled = false;
    el.retryUploadButton.textContent = t('retryUpload');
    el.cancelUploadButton.classList.remove('hidden');
    el.cancelUploadButton.disabled = false;
    el.cancelUploadButton.textContent = t('discardUpload');
    clearRetryTimer();
    const seconds = Math.max(0, Math.min(10, Math.round(Number(waitSeconds) || 0)));
    if (seconds === 0) return;
    el.retryUploadButton.disabled = true;
    let remaining = seconds;
    el.retryUploadButton.textContent = t('retryIn', { seconds: remaining });
    state.retryTimer = setInterval(() => {
      remaining -= 1;
      if (remaining <= 0) {
        clearRetryTimer();
        el.retryUploadButton.disabled = false;
        el.retryUploadButton.textContent = t('retryUpload');
        return;
      }
      el.retryUploadButton.textContent = t('retryIn', { seconds: remaining });
    }, 1000);
  }

  async function fetchJSON(url) {
    const controller = typeof AbortController !== 'undefined' ? new AbortController() : null;
    const timeout = controller ? setTimeout(() => controller.abort(), CONFIG_FETCH_TIMEOUT_MS) : null;
    try {
      const response = await fetch(url, {
        headers: { Accept: 'application/json' },
        cache: 'no-store',
        signal: controller ? controller.signal : undefined,
      });
      if (!response.ok) throw new Error(`Request failed: ${response.status}`);
      return await response.json();
    } finally {
      if (timeout) clearTimeout(timeout);
    }
  }

  async function loadConfig(notifyOnError) {
    if (state.configLoading) return;
    state.configLoading = true;
    const shouldNotify = notifyOnError !== false;
    try {
      try {
        const data = await fetchJSON(CONFIG_ENDPOINT);
        state.maxFileSize = Number(data.max_upload_size) || 0;
        state.maxSizeStatus = 'loaded';
        el.maxSizeMessage.textContent = t('maxSizeValue', { size: formatFileSize(state.maxFileSize) });
      } catch (err) {
        state.maxSizeStatus = 'failed';
        el.maxSizeMessage.textContent = t('maxSizeUnknown');
        if (shouldNotify) showToast(t('configLoadFailed'), 'error');
      }
      try {
        const data = await fetchJSON(RETENTION_POLICY_ENDPOINT);
        const seconds = Number(data.retention_seconds) || 86400;
        state.retentionSeconds = seconds;
        const uploadSeconds = Number(data.upload_max_duration_seconds) || 0;
        state.uploadTimeoutMs = uploadSeconds > 0 ? uploadSeconds * 1000 : 0;
        el.retentionPolicyMessage.textContent = t('retentionDynamic', {
          duration: formatRetentionDuration(seconds),
        });
      } catch (err) {
        state.retentionSeconds = null;
        state.uploadTimeoutMs = 0;
        el.retentionPolicyMessage.textContent = t('retentionDefault');
      }
    } finally {
      state.configLoading = false;
    }
  }

  function retryConfigIfNeeded() {
    if (document.visibilityState !== 'visible' || state.configLoading) return;
    if (state.maxSizeStatus === 'loaded' && state.retentionSeconds !== null) return;
    loadConfig(false);
  }

  function retryConfigAfterReconnect() {
    if (state.configLoading) return;
    if (state.maxSizeStatus === 'loaded' && state.retentionSeconds !== null) return;
    loadConfig(false);
  }

  function acceptTerms() {
    try {
      localStorage.setItem(AUTH_KEY, ACCEPTANCE_STRING);
    } catch (err) {
      /* localStorage may be unavailable */
    }
    state.isAuthenticated = true;
    showSection(el.uploadSection, el.uploadArea);
    showToast(t('termsAccepted'), 'success');
  }

  function selectFile(file) {
    if (!file) return;
    if (state.maxFileSize > 0 && file.size > state.maxFileSize) {
      state.lastSizeErrorFile = file;
      state.selectedFile = null;
      el.fileInput.value = '';
      el.selectedFileContainer.classList.add('hidden');
      el.uploadPrompt.classList.remove('hidden');
      el.sizeError.textContent = t('fileTooLarge', {
        size: formatFileSize(file.size),
        max: formatFileSize(state.maxFileSize),
      });
      el.sizeError.classList.remove('hidden');
      showToast(t('fileTooLargeToast'), 'error');
      syncUploadButton();
      return;
    }
    el.sizeError.classList.add('hidden');
    state.lastSizeErrorFile = null;
    state.selectedFile = file;
    el.selectedFileName.textContent = t('resultFile', { name: file.name });
    el.selectedFileSize.textContent = t('selectedFileSize', { size: formatFileSize(file.size) });
    el.uploadPrompt.classList.add('hidden');
    el.selectedFileContainer.classList.remove('hidden');
    syncUploadButton();
  }

  function resetUI() {
    clearRetryTimer();
    state.phase = 'idle';
    state.selectedFile = null;
    state.lastSizeErrorFile = null;
    state.resultVisible = false;
    state.resultFilename = '';
    state.resultSize = 0;
    state.resultExpiresAt = '';
    state.qrUrl = null;
    state.fileDownloadUrl = null;
    state.fileDeleteUrl = null;
    if (state.xhr) {
      const xhr = state.xhr;
      state.xhr = null;
      xhr.abort();
    }
    el.fileInput.value = '';
    el.selectedFileContainer.classList.add('hidden');
    el.uploadPrompt.classList.remove('hidden');
    el.sizeError.classList.add('hidden');
    el.resultFilename.textContent = '';
    el.resultSize.textContent = '';
    el.resultSize.classList.add('hidden');
    el.resultExpiry.textContent = '';
    el.resultExpiry.classList.add('hidden');
    el.qrPanel.classList.add('hidden');
    el.qrImage.removeAttribute('src');
    el.uploadButton.disabled = false;
    syncUploadButton();
    el.deleteButton.disabled = false;
    initProgressCircle();
    if (state.isAuthenticated) {
      showSection(el.uploadSection, el.uploadArea);
    } else {
      showSection(el.acceptanceSection, el.acceptanceSection);
    }
  }

  function handleUploadClick() {
    if (!state.selectedFile) el.fileInput.click();
  }

  // The label states what the next click does: picking a file while none is
  // selected, uploading once one is. A disabled button would strand the user.
  function syncUploadButton() {
    if (el.uploadButton.disabled) {
      el.uploadButton.textContent = t('uploading');
    } else if (state.selectedFile) {
      el.uploadButton.textContent = t('startUpload');
    } else {
      el.uploadButton.textContent = t('chooseFile');
    }
  }

  function startUpload() {
    if (el.uploadButton.disabled) return;
    if (!state.selectedFile) {
      el.fileInput.click();
      return;
    }
    el.uploadButton.disabled = true;
    syncUploadButton();
    initProgressCircle();
    showSection(el.progressContainer, el.progressCircle);
    uploadFile(state.selectedFile);
  }

  function cancelUpload() {
    const xhr = state.xhr;
    if (!xhr) {
      // No request in flight: the button abandons a failed upload instead.
      resetUI();
      showToast(t('fileRemoved'), 'info');
      return;
    }
    state.xhr = null;
    state.phase = 'idle';
    xhr.abort();
    resetUI();
    showToast(t('uploadAborted'), 'info');
  }

  function retryUpload() {
    if (el.retryUploadButton.disabled) return;
    if (!state.selectedFile) {
      resetUI();
      showToast(t('selectFileFirst'), 'error');
      return;
    }
    clearRetryTimer();
    initProgressCircle();
    setUploadPhase('uploading');
    uploadFile(state.selectedFile);
  }

  function uploadFile(file) {
    const formData = new FormData();
    formData.append('file', file);
    const xhr = new XMLHttpRequest();
    state.xhr = xhr;
    state.phase = 'uploading';
    state.uploadStartTime = Date.now();
    xhr.open('POST', UPLOAD_ENDPOINT, true);
    xhr.timeout = state.uploadTimeoutMs;
    xhr.setRequestHeader('Accept', 'application/json');

    xhr.upload.addEventListener('progress', (event) => {
      if (!event.lengthComputable) return;
      updateProgress((event.loaded / event.total) * 100);
      const elapsed = (Date.now() - state.uploadStartTime) / 1000;
      if (elapsed > 0.1) {
        el.speedInfo.textContent = `${(event.loaded / elapsed / 1024).toFixed(1)} KB/s`;
      }
    });

    // The request body is fully sent here; the server still has to hash,
    // store and register the blob before answering, which can take a while
    // for large files or object storage backends.
    xhr.upload.addEventListener('load', () => {
      if (state.xhr !== xhr) return;
      setUploadPhase('processing');
    });

    xhr.addEventListener('load', () => {
      if (state.xhr !== xhr) return;
      state.xhr = null;
      el.uploadButton.disabled = false;
      syncUploadButton();
      if (xhr.status >= 200 && xhr.status < 300) {
        try {
          handleUploadSuccess(JSON.parse(xhr.responseText));
        } catch (err) {
          handleUploadError(new Error(t('responseFormatError')));
        }
        return;
      }
      // API error messages are English-only, so the UI renders its own text.
      if (xhr.status === 413) {
        // The cached limit may be stale after a runtime settings change.
        loadConfig(false);
        handleUploadError(new Error(fileTooLargeMessage()), { retry: true });
        return;
      }
      if (xhr.status === 408) {
        handleUploadError(new Error(t('uploadTimeout')), { retry: true });
        return;
      }
      if (xhr.status === 503) {
        handleUploadError(new Error(t('serverBusy')), { retry: true, retryAfter: retryAfterSeconds(xhr) });
        return;
      }
      handleUploadError(new Error(httpErrorMessage(xhr.status)));
    });

    xhr.addEventListener('error', () => {
      if (state.xhr !== xhr) return;
      state.xhr = null;
      // A rejected concurrent upload closes the connection before the body is
      // read, so the browser reports a network error instead of the 503.
      handleUploadError(new Error(t('uploadInterrupted')), { retry: true });
    });

    xhr.addEventListener('abort', () => {
      if (state.xhr !== xhr) return;
      state.xhr = null;
      handleUploadError(new Error(t('uploadAborted')));
    });

    xhr.addEventListener('timeout', () => {
      if (state.xhr !== xhr) return;
      state.xhr = null;
      handleUploadError(new Error(t('uploadTimeout')), { retry: true });
    });

    try {
      xhr.send(formData);
    } catch (err) {
      if (state.xhr === xhr) state.xhr = null;
      handleUploadError(new Error(t('uploadFailed')), { retry: true });
    }
  }

  function retryAfterSeconds(xhr) {
    const raw = xhr.getResponseHeader('Retry-After');
    const value = Number(raw);
    if (!Number.isFinite(value) || value <= 0) return 1;
    return Math.min(10, Math.ceil(value));
  }

  function handleUploadSuccess(data) {
    if (!data.url) {
      handleUploadError(new Error(t('noValidLink')));
      return;
    }
    state.fileDownloadUrl = makeUrlAbsolute(data.url);
    state.fileDeleteUrl = makeUrlAbsolute(data.delete_url || data.url);
    state.resultVisible = true;
    state.resultFilename = data.filepath || '';
    state.resultSize = Number(data.size) || 0;
    state.resultExpiresAt = data.expires_at || '';
    let qrURL = '';
    if (data.qr_url) {
      qrURL = makeUrlAbsolute(data.qr_url);
    } else if (data.id && data.filepath) {
      qrURL = makeUrlAbsolute('/qr/' + encodeURIComponent(data.id) + '/' + encodeURIComponent(data.filepath));
    }
    state.qrUrl = qrURL ? makeUrlAbsolute(qrURL) : null;
    if (state.qrUrl) {
      el.qrImage.src = state.qrUrl;
      el.qrPanel.classList.remove('hidden');
    } else {
      el.qrImage.removeAttribute('src');
      el.qrPanel.classList.add('hidden');
    }
    el.resultFilename.textContent = t('resultFile', {
      name: state.resultFilename || t('uploadedFile'),
    });
    if (state.resultSize > 0) {
      el.resultSize.textContent = t('selectedFileSize', { size: formatFileSize(state.resultSize) });
      el.resultSize.classList.remove('hidden');
    } else {
      el.resultSize.classList.add('hidden');
    }
    if (state.resultExpiresAt) {
      el.resultExpiry.textContent = t('linkExpiresAt', { expires: formatTimestamp(state.resultExpiresAt) });
      el.resultExpiry.classList.remove('hidden');
    } else {
      el.resultExpiry.classList.add('hidden');
    }
    el.deleteButton.classList.toggle('hidden', !data.delete_url);
    state.selectedFile = null;
    state.phase = 'done';
    clearRetryTimer();
    showSection(el.resultContainer, el.resultFilename);
    showToast(t('uploadSuccess'), 'success');
  }

  function handleUploadError(error, options) {
    const retry = Boolean(options && options.retry);
    el.uploadButton.disabled = false;
    syncUploadButton();
    showToast(error.message || t('uploadFailed'), 'error');
    if (!retry || !state.selectedFile) {
      resetUI();
      return;
    }
    // Keep the selected file so the user can retry the same upload.
    state.phase = 'failed';
    clearRetryTimer();
    el.progressCircle.classList.remove('processing');
    el.progressBar.classList.remove('processing', 'completed');
    el.progressCircle.setAttribute('aria-valuetext', error.message || t('uploadFailed'));
    showSection(el.progressContainer, el.progressCircle);
    el.progressStatus.textContent = error.message || t('uploadFailed');
    el.progressStatus.classList.remove('hidden');
    el.speedRow.classList.add('hidden');
    showRetryButton(options && options.retryAfter);
  }

  function downloadFile() {
    if (!state.fileDownloadUrl) {
      showToast(t('noDownloadLink'), 'error');
      return;
    }
    const link = document.createElement('a');
    link.href = state.fileDownloadUrl;
    link.download = '';
    document.body.appendChild(link);
    link.click();
    document.body.removeChild(link);
  }

  async function copyText(text) {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      try {
        await navigator.clipboard.writeText(text);
        return true;
      } catch (err) {
        /* fall through to fallback */
      }
    }
    const textarea = document.createElement('textarea');
    textarea.value = text;
    textarea.setAttribute('readonly', '');
    textarea.classList.add('copy-helper');
    document.body.appendChild(textarea);
    textarea.focus();
    textarea.select();
    let ok = false;
    try {
      ok = document.execCommand('copy');
    } catch (err) {
      ok = false;
    }
    document.body.removeChild(textarea);
    return ok;
  }

  async function copyLink() {
    if (!state.fileDownloadUrl) {
      showToast(t('noDownloadLinkCopy'), 'error');
      return;
    }
    const ok = await copyText(state.fileDownloadUrl);
    showToast(ok ? t('linkCopied') : t('copyFailed'), ok ? 'success' : 'error');
  }

  function showDeleteDialog() {
    if (!el.deleteDialog || typeof el.deleteDialog.showModal !== 'function') {
      return Promise.resolve(window.confirm(t('deleteConfirm')));
    }
    el.deleteDialog.showModal();
    el.deleteDialogCancel.focus();
    return new Promise((resolve) => {
      state.dialogResolver = resolve;
    });
  }

  function closeDeleteDialog(confirmed) {
    const resolve = state.dialogResolver;
    state.dialogResolver = null;
    if (el.deleteDialog && el.deleteDialog.open) el.deleteDialog.close();
    if (resolve) resolve(confirmed);
  }

  async function deleteFile() {
    if (!state.fileDeleteUrl) {
      showToast(t('noDeleteUrl'), 'error');
      return;
    }
    const confirmed = await showDeleteDialog();
    if (!confirmed) {
      el.deleteButton.focus({ preventScroll: true });
      return;
    }
    el.deleteButton.disabled = true;
    try {
      const response = await fetch(state.fileDeleteUrl, { method: 'DELETE', headers: { Accept: 'application/json' } });
      if (response.ok) {
        showToast(t('deleteSuccess'), 'success');
        resetUI();
        return;
      }
      showToast(httpErrorMessage(response.status), 'error');
    } catch (err) {
      showToast(t('networkError'), 'error');
    }
    el.deleteButton.disabled = false;
    el.deleteButton.focus({ preventScroll: true });
  }

  async function handleDrop(event) {
    event.preventDefault();
    el.uploadArea.classList.remove('drag-over');
    if (event.dataTransfer && event.dataTransfer.files.length > 0) {
      try {
        el.fileInput.files = event.dataTransfer.files;
      } catch (err) {
        /* Some browsers do not allow assigning FileList; selection still works from state. */
      }
      selectFile(event.dataTransfer.files[0]);
    }
  }

  function init() {
    locale = loadInitialLocale();
    applyTranslations();
    updateLanguageButtons();
    refreshDynamicTexts();
    updateCurlCommands();
    el.serverYear.textContent = String(new Date().getFullYear());
    try {
      state.isAuthenticated = localStorage.getItem(AUTH_KEY) === ACCEPTANCE_STRING;
    } catch (err) {
      state.isAuthenticated = false;
    }
    initProgressCircle();
    showSection(state.isAuthenticated ? el.uploadSection : el.acceptanceSection);
    loadConfig();

    el.confirmAcceptanceBtn.addEventListener('click', acceptTerms);
    document.querySelectorAll('.lang-btn').forEach((btn) => {
      btn.addEventListener('click', () => setLocale(btn.dataset.lang));
    });
    el.uploadArea.addEventListener('click', handleUploadClick);
    el.uploadArea.addEventListener('keydown', (event) => {
      if (event.target !== el.uploadArea) return;
      if (event.key === 'Enter' || event.key === ' ') {
        event.preventDefault();
        handleUploadClick();
      }
    });
    el.fileInput.addEventListener('change', (event) => selectFile(event.target.files[0]));
    el.uploadArea.addEventListener('dragover', (event) => {
      event.preventDefault();
      el.uploadArea.classList.add('drag-over');
    });
    el.uploadArea.addEventListener('dragleave', () => el.uploadArea.classList.remove('drag-over'));
    el.uploadArea.addEventListener('drop', handleDrop);
    el.uploadButton.addEventListener('click', startUpload);
    el.cancelUploadButton.addEventListener('click', cancelUpload);
    el.retryUploadButton.addEventListener('click', retryUpload);
    el.downloadButton.addEventListener('click', downloadFile);
    el.copyLinkButton.addEventListener('click', copyLink);
    el.deleteButton.addEventListener('click', deleteFile);
    el.removeFileBtn.addEventListener('click', (event) => {
      event.stopPropagation();
      resetUI();
      showToast(t('fileRemoved'), 'info');
    });
    el.backToHomeButton.addEventListener('click', resetUI);
    el.qrImage.addEventListener('error', () => el.qrPanel.classList.add('hidden'));
    if (el.deleteDialog) {
      el.deleteDialogCancel.addEventListener('click', () => closeDeleteDialog(false));
      el.deleteDialogConfirm.addEventListener('click', () => closeDeleteDialog(true));
      el.deleteDialog.addEventListener('cancel', (event) => {
        event.preventDefault();
        closeDeleteDialog(false);
      });
      el.deleteDialog.addEventListener('click', (event) => {
        if (event.target !== el.deleteDialog) return;
        const rect = el.deleteDialog.getBoundingClientRect();
        const inside = event.clientX >= rect.left && event.clientX <= rect.right &&
          event.clientY >= rect.top && event.clientY <= rect.bottom;
        if (!inside) closeDeleteDialog(false);
      });
    }
    document.addEventListener('visibilitychange', retryConfigIfNeeded);
    window.addEventListener('online', retryConfigAfterReconnect);
    window.addEventListener('beforeunload', (event) => {
      if (!state.xhr && !state.selectedFile) return;
      event.preventDefault();
      event.returnValue = '';
    });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
