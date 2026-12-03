import {
  DeleteObjectCommand,
  GetObjectCommand,
  ListObjectsV2Command,
  PutObjectCommand,
  S3Client,
} from "@aws-sdk/client-s3";

// The chunk bucket the API instances share (the e2e stack's `s3` service), read and written by the
// runner for assertions on what is stored (no plaintext, chunks deleted) and for the tampering and
// sweep scenarios. Never used by the product itself. Keys of the main instances (empty prefix):
//   chunks/<vault>/<item>/<index>   staging/<vault>/<item>/<index>-<random>

const ENDPOINT = process.env.E2E_S3_ENDPOINT ?? "http://s3:7070";
export const BUCKET = process.env.E2E_S3_BUCKET ?? "zara-chunks";

let client: S3Client | undefined;

function s3(): S3Client {
  client ??= new S3Client({
    endpoint: ENDPOINT,
    region: "us-east-1",
    forcePathStyle: true,
    credentials: {
      accessKeyId: process.env.E2E_S3_ACCESS_KEY_ID ?? "",
      secretAccessKey: process.env.E2E_S3_SECRET_ACCESS_KEY ?? "",
    },
    // Only where the S3 API requires checksums: several S3-compatible services refuse the SDK's
    // default ones.
    requestChecksumCalculation: "WHEN_REQUIRED",
    responseChecksumValidation: "WHEN_REQUIRED",
  });
  return client;
}

/** Every key under `prefix`, sorted. */
export async function listKeys(prefix: string): Promise<string[]> {
  const keys: string[] = [];
  let token: string | undefined;
  do {
    const page = await s3().send(
      new ListObjectsV2Command({ Bucket: BUCKET, Prefix: prefix, ContinuationToken: token }),
    );
    for (const obj of page.Contents ?? []) if (obj.Key) keys.push(obj.Key);
    token = page.IsTruncated ? page.NextContinuationToken : undefined;
  } while (token);
  return keys.sort();
}

export async function getObject(key: string): Promise<Buffer> {
  const out = await s3().send(new GetObjectCommand({ Bucket: BUCKET, Key: key }));
  return Buffer.from(await out.Body!.transformToByteArray());
}

export async function putObject(key: string, body: Buffer): Promise<void> {
  await s3().send(new PutObjectCommand({ Bucket: BUCKET, Key: key, Body: body }));
}

export async function deleteObject(key: string): Promise<void> {
  await s3().send(new DeleteObjectCommand({ Bucket: BUCKET, Key: key }));
}

/** The key of a committed chunk of the main instances. */
export const chunkKey = (vaultId: string, itemId: string, index: number) =>
  `chunks/${vaultId}/${itemId}/${index}`;
