"""从办事大厅原件的坐标生成五组全合成回归材料，保留 DOCX 模板结构。"""

import argparse
import hashlib
import io
import json
import re
import tempfile
import zipfile
from pathlib import Path

from docx import Document
from lxml import etree
from PIL import Image, ImageDraw, ImageFont

from docx_patcher import apply_patches, coordinates

# 名称、单位和业务内容均为独立编写的测试数据。
CASES = [
    ("case_01_positive", "青岚公共服务中心", "公共服务办理系统", "办件流转模块",
     "信息发布模块", "进度查询模块", "服务办理记录", "办事人员信息", "青岚服务端", "公共服务", False),
    ("case_02_grade_mismatch", "星澜合成教学医院", "医院预约服务系统", "挂号排班模块",
     "服务公告模块", "候诊查询模块", "预约办理记录", "预约人员信息", "星澜预约端", "卫生", False),
    ("case_03_cross_doc_conflict", "江晴合成水务有限公司", "智慧水务客服系统", "报装受理模块",
     "停水公告模块", "工单查询模块", "水务工单记录", "用水联系人信息", "江晴水务端", "其他", True),
    ("case_04_time_and_form_missing", "清禾合成大学", "高校教务服务系统", "选课办理模块",
     "教务公告模块", "成绩查询模块", "教务办理记录", "师生联系信息", "清禾教务端", "教育", False),
    ("case_05_semantic_and_typo", "北辰合成供应链有限公司", "国企供应链管理系统", "订单办理模块",
     "采购公告模块", "履约查询模块", "供应链业务记录", "供应商联系人信息", "北辰供应端", "其他", True),
]

TITLE = "定级报告"
SITE = "合成测试园区本单位机房"
DIRECTOR = "顾示安"
SECURITY = "信息安全部"
DATA = "数据管理部"
DATA_OWNER = "周示宁"
PORTAL = "本单位统一服务门户"
DATE = "2026年7月2日"
IMAGE_FONT = Path("/System/Library/Fonts/STHeiti Medium.ttc")


def credit_code(index, enterprise):
    """用途 按标准字符表生成专供测试的信用代码。
    参数 index 为样本序号，enterprise 表示企业类测试单位。
    返回值 带校验位的 18 字符合成代码。
    """
    alphabet = "0123456789ABCDEFGHJKLMNPQRTUWXY"
    body = ("91" if enterprise else "12") + "330102" + f"BENCH{index:04d}"
    weights = (1, 3, 9, 27, 19, 26, 16, 17, 20, 29, 25, 13, 8, 24, 10, 30, 28)
    check = -sum(alphabet.index(ch) * weight for ch, weight in zip(body, weights)) % 31
    return body + alphabet[check]


def industry_selection(template, industry):
    """用途 保留原有行业选项，只变更选中标记和其他行业实填。
    参数 template 为原模板行业格，industry 为合成行业名称。
    返回值 保留全部印刷选项的实填文字。
    """
    text = template.replace("√", "").replace("☑", "")
    if industry == "教育":
        return re.sub(r"(\d{2}\s*教育)", r"√\1", text, count=1)
    replacement = "智慧水务" if industry == "其他" else industry
    return re.sub(r"\b(99|9)\s*其他[^\n]*", rf"√\1其他 {replacement}", text, count=1)


def form_values(profile, index, base):
    """用途 将合成单位、人工角色、网络选项和日期映射到原表坐标。
    参数 profile 为行业设定，index 为样本序号，base 为实际字段坐标。
    返回值 不含真实名称或号码的备案表坐标补丁。
    """
    _, org, system, a, b, c, business, person, app, industry, enterprise = profile
    industry_text = industry_selection(base["form:t:1:r:16:c:1"], industry)
    if index == 5:
        industry_text = industry_text.replace("智慧水务", "供应链服务")
    summary = (f"{system}包括{a}、{b}、{c}，为本单位人员办理业务、发布通知和查询进度。"
               f"与{PORTAL}互联，仅作访问跳转，不交换数据。")
    return {
        "form:p:12": f"备 案 单 位：{org}（盖章）", "form:p:13": f"备 案 日 期：{DATE}",
        "form:p:42": "表二（1/1）定级对象情况", "form:p:43": "表三（1/1）定级对象定级情况",
        "form:p:45": "表四（1/1）新技术新应用场景信息表",
        "form:t:1:r:0:c:1": org, "form:t:1:r:1:c:1": credit_code(index, enterprise),
        "form:t:1:r:2:c:1": "浙江 省(自治区、直辖市)  杭州 市(区、市、州、盟)\n上城 区(区、市、旗)  详细地址合成测试园区1号",
        "form:t:1:r:3:c:1": "310000", "form:t:1:r:3:c:6": "330102",
        "form:t:1:r:4:c:2": DIRECTOR, "form:t:1:r:4:c:6": "分管负责人",
        "form:t:1:r:5:c:2": "0571-55550101", "form:t:1:r:5:c:6": "head@example.invalid",
        "form:t:1:r:6:c:1": SECURITY, "form:t:1:r:7:c:2": DIRECTOR,
        "form:t:1:r:7:c:6": "主任", "form:t:1:r:8:c:2": "0571-55550102",
        "form:t:1:r:8:c:6": "security@example.invalid", "form:t:1:r:9:c:2": "19900000101",
        "form:t:1:r:10:c:1": DATA, "form:t:1:r:11:c:2": DATA_OWNER,
        "form:t:1:r:11:c:6": "部门负责人", "form:t:1:r:12:c:2": "0571-55550103",
        "form:t:1:r:12:c:6": "data@example.invalid", "form:t:1:r:13:c:2": "19900000102",
        "form:t:1:r:15:c:1": ("1党委机关  2政府机关  3事业单位  √4企业  9其他" if enterprise
                             else "1党委机关  2政府机关  √3事业单位  4企业  9其他"),
        "form:t:1:r:16:c:1": industry_text,
        "form:t:1:r:17:c:1": "1个", "form:t:1:r:17:c:3": "1个",
        "form:t:1:r:19:c:1": "1个", "form:t:1:r:19:c:7": "1个",
        "form:t:2:r:0:c:2": system, "form:t:2:r:0:c:7": "0", "form:t:2:r:0:c:8": str(index),
        "form:t:2:r:1:c:2": "通信网络设施 √信息系统（采用：1云计算技术 √2移动互联技术\n3物联网技术 4工业控制技术 5大数据技术  9其他）\n数据资源",
        "form:t:2:r:3:c:2": summary,
        "form:t:2:r:4:c:2": "10全国  11跨省（区、市） 跨     个\n20全省（区、市）  21跨地（市、区） 跨     个\n√30地（市、区）内\n99其它",
        "form:t:2:r:5:c:2": "√1单位内部人员  2社会公众人员  3两者均包括  9其他",
        "form:t:2:r:8:c:2": f"1与其他行业系统连接     2与本行业其他单位系统连接\n√3与本单位其他系统连接：{PORTAL}   9其它",
        "form:t:3:r:13:c:2": f"√有      无       附件名称 {TITLE}.docx",
        "form:t:3:r:14:c:2": "已评审  √未评审   附件名称",
        "form:t:3:r:15:c:2": "有      √无（如选择有请填下两项）",
        "form:t:3:r:16:c:2": "",
        "form:t:3:r:17:c:2": "已审核  未审核    附件名称",
        "form:t:3:r:18:c:0": f"填表人：{DIRECTOR}",
        "form:t:4:r:12:c:2": "√是        否\n（若为否，则以下移动互联应用场景补充信息无需填写）",
        "form:t:4:r:13:c:2": app,
        "form:t:4:r:14:c:2": "公共WIFI √专用WIFI 移动通信网",
        "form:t:4:r:15:c:2": "√通用终端 专用终端",
        **data_form_values(6, business), **data_form_values(7, person),
    }


def data_form_values(table, name):
    """用途 填写一张表六的名称、责任与虚构存储机房。
    参数 table 为表格索引，name 为同报告一致的数据分类单元。
    返回值 当前表六的合成坐标补丁。
    """
    prefix = f"form:t:{table}:r:"
    return {prefix + suffix: text for suffix, text in {
        "0:c:1": name, "2:c:1": DATA, "2:c:3": DATA_OWNER,
        "10:c:1": f"1私有云\n2公有云\n3混合云\n4政务云\n√5非云计算平台：{SITE}",
        "11:c:1": f"√1本单位机房：{SITE}\n2外单位机房\n3国内第三方托管机房",
        "12:c:1": f"√1境内：{SITE}\n2境外",
    }.items()}


def report_values(profile):
    """用途 在 R01–R14 原有段落与子系统表内填写一致的行业事实。
    参数 profile 为合成系统角色、业务模块和数据的设定。
    返回值 替换源信息并与备案表同口径的报告坐标补丁。
    """
    _, org, name, a, b, c, business, person, app, _, _ = profile
    return {
        "report:p:1": f"{org}{name}",
        "report:p:6": (f"{name}建设时间：2026年4月。实际投入运行日期：2026年5月1日。"
                       f"{org}负责建设和运行维护，{SECURITY}是该定级对象的安全主管部门，"
                       f"{org}为该定级对象的定级责任单位，承担网络安全和数据安全保护责任。"),
        "report:p:8": f"{name}部署在{SITE}，部署范围为局域网，网络性质为业务专网。",
        "report:p:9": ("网络划分为接入区、服务器区和安全管理区。接入区部署交换机和防火墙，"
                       "防火墙连接服务器区并控制访问。服务器区部署应用服务器和数据库服务器，"
                       "安全管理区部署日志审计服务器并收集防火墙日志。各区仅在本单位业务专网互联。"),
        "report:p:12": f"{name}网络拓扑图",
        "report:p:13": (f"本系统采用移动互联技术。移动应用软件名称：{app}。"
                        "只使用本单位专用WIFI和通用终端。未采用云计算、物联网、工业控制、大数据技术。"),
        "report:p:14": "本次定级范围为业务专网内的接入区、服务器区、安全管理区及边界防火墙。系统不开放互联网访问。",
        "report:p:16": (f"{name}包括{a}、{b}、{c}，为本单位人员办理业务、发布通知和查询进度，"
                        f"服务范围为地市内。该对象与{PORTAL}互联，仅作访问跳转，不交换数据。"),
        "report:p:19": (f"本系统的数据分类最小单元共2类，分别为{business}、{person}。"
                        f"{business}属于一般数据。{person}属于一般数据。"
                        f"两类数据均存储于{SITE}的数据库，涉及采集、存储和使用，不向外部传输。"
                        f"{DATA}负责数据安全管理，数据安全负责人为{DATA_OWNER}。"),
        "report:p:21": (f"{org}为定级责任单位，网络安全保护义务由{org}履行。"
                        f"{SECURITY}负责日常网络安全工作，由{DIRECTOR}担任直接负责的主管人员。"
                        f"{DATA}负责数据安全管理，数据安全负责人为{DATA_OWNER}。"),
        "report:p:25": (f"业务信息包括{business}和{person}。"
                        f"{business}含业务申请、办理状态和结果，约58GB，月增长量0.5GB。"
                        f"{person}含姓名和内部人员编号，涉及一般个人信息2.2万条，约1GB，月增长量0.5GB。"),
        "report:p:28": (f"若{business}被篡改，已完成的业务可能被错误退回，人员需重复提交。"
                        f"若{person}泄露，个人身份和业务状态可能被冒用，侵害公民、法人和其他组织的合法权益。"),
        "report:p:37": (f"{name}为本单位人员提供{a}、{b}、{c}对应的业务办理、通知查阅和进度查询服务。"
                        "服务覆盖地市内。本系统为独立业务应用。"),
        "report:p:40": (f"系统服务中断会导致{a}不能受理新申请，{c}无法查询办理结果，"
                        "申请人因无法在规定日期内完成业务而受到损失。"),
        "report:p:48": (f"定级对象的安全保护等级取业务信息和系统服务安全保护等级的较高者，"
                        f"最终确定{name}的网络安全保护等级为第二级。定级日期：{DATE}。"),
        "report:p:50": f"{org}（盖章）", "report:p:51": DATE,
        "report:t:0:r:1:c:1": a, "report:t:0:r:1:c:2": "接收并登记申请，通知人员跟进办理。",
        "report:t:0:r:2:c:1": b, "report:t:0:r:2:c:2": "发布和归档通知，供本单位人员查阅。",
        "report:t:0:r:3:c:1": c, "report:t:0:r:3:c:2": "查询申请状态及办理结果。",
        "report:t:3:r:1:c:0": name,
    }


def negative_patches(index, profile, values):
    """用途 为某一行业加入事先定义的两项独立异常并声明标签。
    参数 index 为样本序号，profile 为合成设定，values 为已结清的坐标补丁。
    返回值 变化后的坐标补丁和对应的黄金预期。
    """
    if index == 2:
        loc = "report:p:19"
        values[loc] = values[loc].replace(f"{profile[6]}属于一般数据", f"{profile[6]}属于重要数据")
        values["report:p:32"] = "依据业务信息受到破坏时所侵害的客体及程度，查定级矩阵得出业务信息安全保护等级为第二级。"
        items = [
            stamp("important_data_floor", "protection_level", ["重要数据", "下限", "第二级"],
                  check_key="final_protection_data_floor"),
            stamp("data_classification_conflict", "carried_data", ["重要数据", "一般数据", "不一致"],
                  check_key="filing_report_data_pair"),
        ]
    elif index == 3:
        loc = "report:p:21"
        values[loc] = values[loc].replace(DIRECTOR, "唐示远")
        values["form:t:7:r:4:c:1"] = "√1__1___GB/_____TB（根据数据量级在适合的量级处填写）\n√2_____万条（若为个人信息，填写该数据涉及的个人信息条数）"
        items = [
            stamp("direct_supervisor_conflict", "responsible_person", ["主管人员", "不一致"]),
            stamp("personal_count_missing", "carried_data", ["万条", "空白"]),
        ]
    elif index == 4:
        values["form:t:3:r:18:c:3"] = "填表日期：2026年7月1日"
        values["form:t:6:r:5:c:1"] = "_______GB/______TB（根据数据量级在适合的量级处填写）"
        items = [
            stamp("form_date_before_classification", "classification_date", ["定级时间", "填表日期"],
                  keyword_any=["早于", "不一致"]),
            stamp("monthly_growth_missing", "carried_data", ["月增长量", "未完整填写"]),
        ]
    elif index == 5:
        values["form:t:2:r:6:c:2"] = "√1局域网        2城域网       3广域网      9其他\n实际部署范围：系统服务器分布部署在互联网节点，未在本单位局域网部署。"
        loc = "report:p:9"
        values[loc] = values[loc].replace("数据库服务器", "数据库服物器")
        items = [
            stamp("lan_internet_conflict", "assets", ["局域网", "互联网"],
                  keyword_any=["部署", "不一致", "矛盾"]),
            stamp("terminology_typo", "text", ["数据库服物器"], "建议关注", requires_model=True),
        ]
    else:
        return values, {"expected_max_defects": 0, "must_hit": []}
    return values, {"expected_max_defects": sum(item["severity"] == "明确缺陷" for item in items),
                    "must_hit": items}


def stamp(identifier, rule, keywords, severity="明确缺陷", **extras):
    """用途 登记一项黄金异常的稳定键、规则域、严重度与匹配条件。
    参数 identifier、rule、keywords、severity 为标注字段，extras 为补充匹配约束。
    返回值 评测入口读取的一条黄金标注。
    """
    return {"id": identifier, "rule_id": rule, "severity": severity, "keywords": keywords, **extras}


def synthetic_topology(original):
    """用途 制作用于脱敏副本的虚构网络示意图，保留原图尺寸与图像格式。
    参数 original 为 Word 包里的唯一源 PNG。
    返回值 同尺寸、无原图像素的合成 PNG 字节。
    """
    with Image.open(io.BytesIO(original)) as source:
        width, height = source.size
        dpi = source.info.get("dpi")
    canvas = Image.new("RGB", (width, height), "#ffffff")
    draw = ImageDraw.Draw(canvas)
    font = ImageFont.truetype(str(IMAGE_FONT), max(15, width // 39))
    small = ImageFont.truetype(str(IMAGE_FONT), max(13, width // 51))
    draw.text((width // 2, height // 8), "业务专网拓扑示意", font=font, anchor="mm", fill="#13273d")
    for i, (title, equipment) in enumerate([
        ("接入区", ["交换机", "防火墙"]), ("服务器区", ["应用服务器", "数据库服务器"]),
        ("安全管理区", ["日志审计服务器"]),
    ]):
        left = round(width * (0.06 + i * 0.303))
        right = round(left + width * 0.272)
        top, bottom = round(height * 0.29), round(height * 0.8)
        draw.rounded_rectangle((left, top, right, bottom), radius=16,
                               fill="#eaf2fa", outline="#41668a", width=3)
        center = (left + right) // 2
        draw.text((center, top + height // 12), title, font=font, anchor="mm", fill="#13273d")
        for line, label in enumerate(equipment):
            draw.text((center, top + height // 5 + line * height // 11),
                      label, font=small, anchor="mm", fill="#13273d")
        if i < 2:
            y = (top + bottom) // 2
            draw.line((right, y, round(width * (0.06 + (i + 1) * 0.303)), y), fill="#41668a", width=3)
    draw.text((width // 2, height * 9 // 10), "合成测试资料", font=small, anchor="mm", fill="#45586b")
    stream = io.BytesIO()
    canvas.save(stream, format="PNG", **({"dpi": dpi} if dpi else {}))
    return stream.getvalue()


def scrub_package(path):
    """用途 替换源图片并清理 Word 保存者、公司等原件元数据。
    参数 path 为已完成坐标回填的临时 Word 副本。
    返回值 无，保持 OPC 关系、图片大小和版式 XML。
    """
    with tempfile.TemporaryDirectory(dir=path.parent) as directory:
        output = Path(directory) / path.name
        with zipfile.ZipFile(path) as source, zipfile.ZipFile(output, "w") as target:
            for member in source.infolist():
                blob = source.read(member)
                if member.filename.startswith("word/media/"):
                    if member.filename != "word/media/image1.png":
                        raise ValueError(f"需单独复核未登记图像 {member.filename}")
                    blob = synthetic_topology(blob)
                elif member.filename.startswith("word/embeddings/"):
                    raise ValueError("存在需单独复核的嵌入文件")
                elif member.filename.startswith("docProps/") and member.filename.endswith(".xml"):
                    root = etree.fromstring(blob)
                    for child in list(root):
                        if member.filename.endswith("custom.xml") or etree.QName(child).localname in {
                            "creator", "lastModifiedBy", "title", "subject", "description", "keywords",
                            "identifier", "category", "Company", "Manager", "HyperlinkBase",
                        }:
                            root.remove(child)
                    blob = etree.tostring(root, encoding="UTF-8", xml_declaration=True, standalone=True)
                target.writestr(member, blob)
        output.replace(path)


def build(form_path, report_path, suite, only=None):
    """用途 逐案应用合成坐标、清理隐私并写入黄金标签。
    参数 form_path、report_path 为已转成 DOCX 的原件及报告，suite 为生成目录，only 可限制单案。
    返回值 无，写入五个独立样本目录。
    """
    base = {loc: node.text for loc, node in coordinates(Document(form_path), "form").items()}
    for index, profile in enumerate(CASES, start=1):
        if only is not None and profile[0] != only:
            continue
        values = form_values(profile, index, base) | report_values(profile)
        values, expected = negative_patches(index, profile, values)
        patches = [{"loc": loc, "new_text": text} for loc, text in values.items()]
        case = suite / profile[0]
        case.mkdir(parents=True, exist_ok=True)
        docs = {"form": Document(form_path), "report": Document(report_path)}
        apply_patches(docs, patches)
        generated_hashes = {}
        for kind, filename in (("form", "备案表.docx"), ("report", "定级报告.docx")):
            path = case / filename
            docs[kind].save(path)
            scrub_package(path)
            generated_hashes[filename] = hashlib.sha256(path.read_bytes()).hexdigest()
        for name, body in (
            ("patch.json", patches),
            ("expected.json", expected),
            ("generated.json", {"generated_sha256": generated_hashes}),
        ):
            (case / name).write_text(json.dumps(body, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def main():
    """用途 解析本地生成命令，并执行全部坐标补丁。
    参数 无，从命令行读取两份原件路径和输出目录。
    返回值 无，异常交由命令行输出。
    """
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--form", required=True, type=Path)
    parser.add_argument("--report", required=True, type=Path)
    parser.add_argument("--suite", required=True, type=Path)
    parser.add_argument("--case", choices=[profile[0] for profile in CASES])
    args = parser.parse_args()
    build(args.form, args.report, args.suite, args.case)


if __name__ == "__main__":
    main()
