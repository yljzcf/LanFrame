// 看一张图，写出标签和提示词。用 Mac 自带的本地大模型，不联网。Go 不能直接用 Swift 的接口，所以单独编译成一个小程序，见 app/describe.go。
//
//	lan-describe -check           这台 Mac 能不能用，能用时退出码是 0
//	lan-describe scene|role       图片从标准输入进来，结果是一行 JSON：{"字段":["词","词"]}
//	lan-describe prompt           同上，结果是 {"en":["…"],"zh":["…"]}
//
// 要 macOS 27、M 系列芯片，并且打开了 Apple 智能。
import Foundation
import FoundationModels
import ImageIO

struct Field { let key: String, about: String, options: [String], most: Int; var least = 1 }

// 先让它用一句话说清楚看到了什么，再填后面的，名字放在最后：这样起的名字具体，不会都叫“街道”“房间”
let sceneFields = [
  Field(key: "see", about: "用一句话说清楚这是什么地方、建筑什么样、有哪些陈设，不提人", options: [], most: 1),
  Field(key: "place", about: "在室内还是室外", options: ["室内", "室外"], most: 1),
  Field(key: "style", about: "画面风格：照片、实拍、电影感的算写实，动漫、插画、三维卡通的算非写实", options: ["写实", "非写实"], most: 1),
  Field(key: "site", about: "地点的种类，例如 医院、学校走廊、老街、宫殿、森林", options: [], most: 2),
  Field(key: "time", about: "看光线判断的时间", options: ["清晨", "白天", "黄昏", "夜晚", "看不出"], most: 1),
  Field(key: "mood", about: "天气、光线或氛围，例如 雨天、逆光、破败、温馨", options: [], most: 3, least: 2),
  Field(key: "things", about: "画面里显眼的建筑和物件，看得清楚的才写", options: [], most: 5, least: 3),
  Field(key: "name", about: "给这个地方起个具体的名字，四到八个字，像片场通告单上的写法，例如 医院走廊、海边码头、哥特王座厅、石板老街", options: [], most: 1),
]
let roleFields = [
  Field(key: "hair", about: "发型和发色，例如 黑色长发、短卷发、银发", options: [], most: 2),
  Field(key: "wear", about: "穿的衣服，例如 西装、白衬衫、礼服", options: [], most: 3),
  Field(key: "extra", about: "眼镜、首饰、帽子、兽耳这类配饰，没有就空着", options: [], most: 3, least: 0),
  Field(key: "feel", about: "人物给人的感觉，例如 清冷、阳光、阴郁", options: [], most: 2),
]

func fail(_ text: String) -> Never { FileHandle.standardError.write(Data((text + "\n").utf8)); exit(1) }

@main struct Main {
  static func main() async {
    let what = CommandLine.arguments.dropFirst().first ?? ""
    let model = SystemLanguageModel(guardrails: .permissiveContentTransformations)
    guard case .available = model.availability else { fail("这台 Mac 没有打开 Apple 智能") }
    if what == "-check" { return }
    let data = FileHandle.standardInput.readDataToEndOfFile()
    guard let src = CGImageSourceCreateWithData(data as CFData, nil),
      let img = CGImageSourceCreateThumbnailAtIndex(src, 0, [kCGImageSourceCreateThumbnailFromImageAlways: true, kCGImageSourceThumbnailMaxPixelSize: 896, kCGImageSourceCreateThumbnailWithTransform: true] as CFDictionary)
    else { fail("图片打不开") }
    do {
      let out = what == "prompt" ? try await prompt(model, img) : try await fields(model, img, what == "scene" ? sceneFields : roleFields, scene: what == "scene")
      print(String(decoding: try JSONSerialization.data(withJSONObject: out, options: [.sortedKeys]), as: UTF8.self))
    } catch { fail(String(describing: error)) }
  }

  static func fields(_ model: SystemLanguageModel, _ img: CGImage, _ list: [Field], scene: Bool) async throws -> [String: [String]] {
    let props = list.map { f in
      let one = f.options.isEmpty ? DynamicGenerationSchema(type: String.self) : DynamicGenerationSchema(name: f.key + "Option", anyOf: f.options)
      return DynamicGenerationSchema.Property(name: f.key, description: f.about, schema: DynamicGenerationSchema(arrayOf: one, minimumElements: f.least, maximumElements: f.most))
    }
    let schema = try GenerationSchema(root: DynamicGenerationSchema(name: "Labels", properties: props), dependencies: [])
    let session = LanguageModelSession(model: model, instructions: scene
      ? "你给影视素材库的场景图写标签。只看环境，不写人物。每个词两到五个字，用简体中文，只写画面里真的看得到的，不要猜国家和城市。"
      : "你给影视素材库的角色图写标签，方便按造型查找。只写发型、衣服、配饰和气质，不写年龄、国籍、种族和身材。每个词两到五个字，用简体中文，只写画面里真的看得到的。")
    let r = try await session.respond(schema: schema, options: GenerationOptions(samplingMode: .greedy)) { Attachment(img); "给这张图写标签。" }
    var out: [String: [String]] = [:]
    for f in list where f.key != "see" { out[f.key] = try r.content.value([String].self, forProperty: f.key).map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty && $0 != "看不出" } }
    return out
  }

  static func prompt(_ model: SystemLanguageModel, _ img: CGImage) async throws -> [String: [String]] {
    let en = LanguageModelSession(model: model, instructions: "You write prompts for an image generator. Describe only the empty environment, never people, clothes or faces.")
    let a = try await en.respond(options: GenerationOptions(samplingMode: .greedy)) { Attachment(img); "Write one English prompt of 40 to 60 words that recreates this location without people: place, architecture, materials, props, time of day, light, colour, camera. Reply with the prompt only." }.content
    let zh = LanguageModelSession(model: model, instructions: "把用户给的画面描述翻译成通顺的简体中文，只回答译文。")
    let b = try await zh.respond(to: a, options: GenerationOptions(samplingMode: .greedy)).content
    return ["en": [a.trimmingCharacters(in: .whitespacesAndNewlines)], "zh": [b.trimmingCharacters(in: .whitespacesAndNewlines)]]
  }
}
