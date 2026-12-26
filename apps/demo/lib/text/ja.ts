// 用語は国税庁の資料に合わせる(docs/domain/japan-qualified-invoice.md)。
import { RUNS_PER_DAY, RUNS_PER_VISITOR } from "../limits-public.ts"
import type { Text } from "./en.ts"

export const ja: Text = {
  meta: {
    title: "jade-invoicing：日本とドイツの請求書を発行する API",
    description:
      "日本の適格請求書とドイツの電子請求書を、稼働中の API で実際に発行し、下書きから PDF・XRechnung・署名付き Webhook まで順に確認できます。登録は不要です。オープンソースです。",
    run: "請求書1件の流れ",
  },
  skip: "本文へ移動",
  nav: { label: "サイト", source: "ソースコード", contract: "API 仕様", other: "English", home: "jade-invoicing のトップへ" },

  hero: {
    title: "請求書が、五画で仕上がります。",
    lead: "jade-invoicing は、日本とドイツの税務ルールに沿って請求書を発行する API です。4件の請求書から1つを選ぶと、下書きから保存用のファイルになるまでを順に確認できます。どの手順も稼働中の API への実際のリクエストで、応答もそのまま表示します。",
    aside: "登録も入力も不要です。1分ほどで終わります。",
    choose: "請求書を選ぶ",
    chart: "漢字の「玉」。五画に書き順の番号が付いています。",
  },
  strokes: [
    { name: "下書き", what: "税額を計算します" },
    { name: "発行", what: "番号を付けて確定します" },
    { name: "ファイル", what: "PDF（ドイツは XML も）" },
    { name: "Webhook", what: "署名して送り、検証します" },
    { name: "記録", what: "API の送信記録に残ります" },
  ],

  picker: {
    title: "2つの税制、4件の請求書",
    lead: "選べるのは請求書だけです。売り手・買い手・商品はすべて架空の固定データなので、入力した文字が API に届くことはありません。",
    countries: { de: "ドイツ", jp: "日本" },
    sellers: { de: "Muster Software GmbH（ミュンヘン）", jp: "見本茶舗株式会社" },
    columns: { item: "品目", quantity: "数量 × 単価", rate: "税率", net: "税抜金額" },
    start: "下書きを作成する",
    starting: "下書きを作成しています…",
  },
  scenarios: {
    "de-rates": {
      title: "税率が2つある請求書",
      what: "コンサルティングと書籍では税率が違います。ZUGFeRD 形式の PDF と XRechnung ができます。",
      gloss: ["コンサルティング", "専門書"],
    },
    "de-void": {
      title: "後から取り消す請求書",
      what: "発行した請求書は削除しません。取消しの書類（Rechnungskorrektur）をもう1通発行します。",
      gloss: ["ソフトウェア利用料 12か月"],
    },
    "jp-rounding": {
      title: "1円の差が出る端数処理",
      what: "消費税の端数処理は、税率ごとに1回です。明細ごとの端数処理は認められず、この例では税額も変わります。",
      gloss: [],
    },
    "jp-return": {
      title: "商品が返品された場合",
      what: "元の請求書を明記した適格返還請求書を発行します。",
      gloss: [],
    },
  },

  checks: {
    title: "このページで確認できることと、その根拠",
    rows: [
      { claim: "請求書番号は連番です。同時に何件発行しても欠番は出ません。", link: "ADR 0016", href: "docs/adr/0016-issue-void-correct-and-outbox.md" },
      { claim: "発行した請求書は変更できません。コードに誤りがあっても、データベースが変更を拒否します。", link: "ADR 0007", href: "docs/adr/0007-data-model-invariants-in-postgres.md" },
      { claim: "XML は KoSIT の検証ツールで、PDF は veraPDF と Mustang で、CI のたびに検証しています。", link: "ADR 0021", href: "docs/adr/0021-zugferd-file-from-a-typst-pdf.md" },
      { claim: "Webhook には署名を付け、届かなければ最長3日間再送します。プライベートネットワーク内の宛先には送りません。", link: "ADR 0022", href: "docs/adr/0022-webhook-delivery-worker.md" },
      { claim: "税のルールには、すべて法令や公的資料の出典を付けています。", link: "ルールと出典", href: "docs/domain/README.md" },
      { claim: `すべて無料プランで動かしており、発行した請求書は消せません。そのため、発行は国ごとに1日${RUNS_PER_DAY}件、お一人${RUNS_PER_VISITOR}件までです。`, link: "ADR 0023", href: "docs/adr/0023-public-demo.md" },
      { claim: "コードは、Hamza Pratama の指示のもとで AI コーディングエージェントが書きました。誰が何を決め、何に失敗したかも記録しています。", link: "開発の進め方", href: "docs/ai-workflow.md" },
    ],
  },
  footer: {
    by: "制作：Hamza Pratama（ソフトウェアエンジニア）",
    portfolio: "ポートフォリオ",
    disclaimer: "このページの会社名・人名・番号はすべて架空のものです。法律や税務の助言ではありません。",
  },

  run: {
    back: "4件の請求書に戻る",
    journal: "記録帳",
    document: "書類",
    now: {
      draft: "下書きができました。発行すると、番号が付いて確定します。",
      issued: "請求書を発行しました。ファイルと Webhook を待っています。",
      toVoid: "請求書を発行し、確定しました。ここで、誤りが見つかったとします。",
      toReturn: "請求書を発行し、確定しました。ここで、商品が返品されたとします。",
      voided: "2通とも発行済みです。ファイルと Webhook を待っています。",
      complete: (seconds) => `完了しました。Webhook は、発行から${seconds}秒で届きました。`,
      completePlain: "完了しました。五画すべてがそろいました。",
      failed: "請求書は発行済みですが、作成できなかったファイルがあります。",
      slow: "いつもより時間がかかっています。請求書は発行済みです。このまま確認を続けます。",
      stopped: "自動の確認を終了しました。もう一度確認するには、ページを再読み込みしてください。",
    },
    actions: {
      issue: "請求書を発行する",
      issuing: "発行しています…",
      void: { "de-void": "請求書を取り消す", "jp-return": "適格返還請求書を発行する" },
      voiding: "処理しています…",
      next: (title) => `次は「${title}」`,
    },
    made: (when) => `実行日時：${when}`,

    draft: "明細を受け取った API が、税額を計算しました。下書きにはまだ番号がなく、変更もできます。",
    perRate: (rate, base, tax) => `${base}の${rate}は${tax}`,
    issueWait: "まだ発行していません。",
    issue: (number) => `請求書番号は${number}です。売り手の連番から次の番号が付きました。これ以降の変更は、データベースがすべて拒否します。`,
    rounding: {
      caption: "この請求書の消費税額",
      once: "税率ごとに1回の端数処理",
      onceNote: "請求書の税額",
      line: "明細ごとの端数処理",
      lineNote: "認められません",
      source: "国税庁 インボイスQ&A 問57",
    },
    voidStroke: { "de-void": "取消し", "jp-return": "返品" },
    voidWait: { "de-void": "まだ取り消していません。", "jp-return": "返品はまだありません。" },
    void: {
      "de-void": (credit, invoice) => `請求書${invoice}を打ち消す書類（番号${credit}）を、同じ金額と理由を付けて発行しました。どちらの書類も削除されません。`,
      "jp-return": (credit, invoice) => `適格返還請求書（番号${credit}）に、元の請求書${invoice}の番号・取引年月日・税率を記載しました。どちらの書類も削除されません。`,
    },
    filesWait: "ファイルは、請求書を発行した後に作成します。",
    files: "保存済みの金額をもとに作成しました。作成後のファイルが変わることはありません。",
    filesPending: "API がファイルを作成しています。通常は3秒から15秒ほどかかります。",
    fileNames: { zugferd: "XML を埋め込んだ PDF/A-3（ZUGFeRD）", pdf: "PDF/A-3", xrechnung: "XRechnung（XML 形式の請求書）" },
    fileStatus: { pending: "作成中", failed: "作成できませんでした" },
    fileFailed: "API が5回試みましたが、作成できませんでした。このファイルは復旧の対象として記録されています。請求書は発行済みのままで、内容も変わりません。",
    download: "ダウンロード",
    hookWait: "請求書を発行すると、API がイベントを送信します。",
    hookPending: "API からの通知を待っています。",
    hook: "API からこのサイトに通知が届きました。署名と時刻が正しかったため、204 を返しました。通知に個人情報は含まれません。",
    hookGone: "このサイトには通知の内容が残っていません。API の送信記録では確認できます。",
    hookOld: "古い実行のため、このサイトにも API の直近の送信記録にも通知が残っていません。",
    hookChecked: "署名を検証済み",
    logWait: "API は、送信のたびに結果を記録します。",
    log: (attempts) => (attempts === 1 ? "API の送信記録でも、1回目の送信で届いたことを確認できます。" : `API の送信記録でも、${attempts}回目の送信で届いたことを確認できます。`),
    logMore: "応答がない場合は、最長3日間再送します。",
    events: { "invoice.issued": "請求書の発行", "invoice.voided": "請求書の取消し", "credit_note.issued": "返還・取消し書類の発行" },
    later: "最初の応答はこのサイトに残っていないため、API の現在の応答を表示しています。",
  },

  exchange: { request: "リクエスト", response: "応答", received: "受信した通知", key: "デモ用のキー", ms: "ms" },
  sheet: { view: "書類の表示方法", which: "表示する書類", preview: "プレビュー", pdf: "PDF", xml: "XML", loading: "PDF を開いています…", failed: "PDF を表示できませんでした。ダウンロードはできます。", page: (name) => `${name}の PDF です。同じ内容をプレビューで読めます。`, open: "PDF を開く", digest: "SHA-256 が API の値と一致" },

  notices: {
    unavailable: { title: "API が応答していません。", body: "少し待ってから、もう一度お試しください。始めた実行の内容は API に保存されているため、失われません。", retry: "もう一度試す" },
    limit: { title: "本日分の実行は上限に達しました。", body: "発行した請求書は消せないため、1日の件数を絞っています。日本時間の午前9時に再開します。", latest: "代わりに、直近で完了した実行を表示しています。内容は実際の記録で、操作できる手順はありません。" },
    notFound: { title: "この実行は見つかりませんでした。", body: "アドレスが途中で切れている可能性があります。", home: "4件の請求書へ" },
    offline: "接続が遅いか、切れています。再接続しています…",
  },
}
