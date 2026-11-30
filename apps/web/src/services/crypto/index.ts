// Public surface of the browser cryptography (plan section 3). Pure functions, no React import.

export { fromBase64Url, fromUtf8, lengthPrefixed, toBase64Url, utf8, type Bytes } from "./encoding";
export { DEFAULT_KDF_PARAMS, assertKdfParams, type KdfParams } from "./argon2";
export { DecryptionError } from "./primitives";
export {
  createAccountKey,
  createVaultKey,
  deriveAccountKeys,
  generateSalt,
  openAccountKey,
  openVaultKey,
  openVaultKeyForRotation,
  rewrapAccountKey,
  type AccountKeys,
  type NewAccountKey,
  type NewVaultKey,
} from "./keys";
export {
  buildShareLink,
  formatVaultId,
  generateSharePassword,
  generateTemporaryPassword,
  generateVaultId,
  normalizeSharePassword,
  parseShareLink,
  parseVaultId,
  vaultIdFromFragment,
} from "./identifiers";
export {
  computeVerifier,
  createShareMaterial,
  deriveLink,
  openShare,
  type LinkKeys,
  type ShareMaterial,
} from "./share";
export { sha256OfBlob } from "./digest";
export {
  DEFAULT_CHUNK_SIZE,
  createFileManifest,
  decryptManifest,
  decryptPasswordCopy,
  decryptText,
  decryptVaultIdCopy,
  decryptVaultName,
  encryptManifest,
  encryptPasswordCopy,
  encryptText,
  encryptVaultIdCopy,
  encryptVaultName,
  type FileManifest,
  type ItemContext,
  type NewFileManifest,
} from "./content";
export {
  ciphertextChunksFromBlob,
  decryptChunk,
  decryptFileChunks,
  encryptChunk,
  encryptFileChunk,
  encryptFileChunks,
  type EncryptedChunk,
} from "./chunks";
export { ACCOUNT_KEY_ID, keyStore, vaultKeyId } from "./keyStore";
