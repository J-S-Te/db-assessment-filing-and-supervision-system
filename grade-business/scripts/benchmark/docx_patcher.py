"""按 Word 正文坐标提取和回填文本，保留 OOXML 版式结构。"""

import argparse
import json
import os
from bisect import bisect_right
from difflib import SequenceMatcher
from itertools import accumulate
from pathlib import Path

from docx import Document
from docx.oxml import OxmlElement
from docx.oxml.ns import qn
from docx.table import Table, _Cell


OUTPUT_NAMES = {"form": "备案表.docx", "report": "定级报告.docx"}


def coordinates(document, kind):
    """用途 建立零基正文段落与表格单元格索引，包括可回填的空白位置。
    参数 document 为 python-docx 文档，kind 为 form 或 report。
    返回值 坐标到正文元素的映射，合并单元格只保留第一个逻辑坐标。
    """
    positions = {f"{kind}:p:{index}": p for index, p in enumerate(document.paragraphs)}
    tables = [Table(node, document) for node in document.element.body.xpath(".//w:tbl")]
    visited = set()
    for table_index, table in enumerate(tables):
        for row_index, row in enumerate(table.rows):
            for column, cell in enumerate(row.cells, start=row.grid_cols_before):
                if cell._tc not in visited:
                    visited.add(cell._tc)
                    positions[f"{kind}:t:{table_index}:r:{row_index}:c:{column}"] = cell
    return positions


def extract_map(documents):
    """用途 提取正文段落和唯一表格单元格的非空文本。
    参数 documents 为 form、report 到已打开文档的映射。
    返回值 可写为 JSON 的坐标文本映射。
    """
    result = {}
    for kind, document in documents.items():
        for loc, block in coordinates(document, kind).items():
            if block.text.strip():
                result[loc] = block.text
    return result


def apply_patches(documents, patches):
    """用途 校验坐标后就地回填文档副本的正文值。
    参数 documents 为角色文档映射，patches 为补丁对象或对象数组。
    返回值 无，坐标无效或重复时在写入前抛出 ValueError。
    """
    if isinstance(patches, dict):
        patches = [patches]
    if not isinstance(patches, list):
        raise ValueError("补丁应为 loc/new_text 对象或对象数组")
    positions = {loc: block for kind, doc in documents.items()
                 for loc, block in coordinates(doc, kind).items()}
    updates = {}
    for patch in patches:
        if not isinstance(patch, dict) or not isinstance(patch.get("loc"), str):
            raise ValueError("补丁 loc 必须为坐标字符串")
        loc, text = patch["loc"], patch.get("new_text")
        if loc not in positions or loc in updates:
            raise ValueError(f"坐标不存在或重复: {loc}")
        if not isinstance(text, str):
            raise ValueError(f"坐标 {loc} 的 new_text 必须为字符串")
        updates[loc] = text.replace("\r\n", "\n").replace("\r", "\n")
    for loc, text in updates.items():
        block = positions[loc]
        if isinstance(block, _Cell):
            replace_cell(block, text)
        else:
            replace_paragraph(block, text)


def replace_cell(cell, text):
    """用途 改写物理单元格文本并保留现有段落和格属性。
    参数 cell 为 Word 物理格，text 为目标值，使用换行分隔多段文本。
    返回值 无。目标段落较少时将尾部原段落留空。
    """
    original = cell.text
    if original == text:
        return
    paragraphs = cell.paragraphs
    if text.count("\n") == original.count("\n"):
        # 断行数量不变时保留原段落内部的软换行，避免相邻段落互换版式。
        lines = iter(text.split("\n"))
        segments = ["\n".join(next(lines) for _ in range(p.text.count("\n") + 1))
                    for p in paragraphs]
    else:
        segments = text.split("\n", len(paragraphs) - 1)
    for index, paragraph in enumerate(paragraphs):
        replace_paragraph(paragraph, segments[index] if index < len(segments) else "")


def replace_paragraph(paragraph, text):
    """用途 按原文差异回填文字，在原样式位置保留未修改的文字和非文本元素。
    参数 paragraph 为 Word 段落，text 为目标段落内容。
    返回值 无，Run 属性、换页和内嵌对象保持原样。
    """
    original = paragraph.text
    if original == text:
        return
    runs = paragraph._p.xpath("w:r | w:hyperlink/w:r")
    nodes = [node for run in runs for node in run.xpath("w:br | w:cr | w:noBreakHyphen | w:ptab | w:t | w:tab")
             if str(node)]
    if not nodes:
        if runs:
            append_text(runs[0], text)
        else:
            paragraph.add_run(text)
        return
    parts = [str(node) for node in nodes]
    replacements = distribute_text(parts, original, text)
    for node, previous, updated in zip(nodes, parts, replacements, strict=True):
        if previous != updated:
            update_text_node(node, updated)


def distribute_text(parts, original, target):
    """用途 按最小文本差异把目标文字分配给原有文本节点。
    参数 parts 为原节点的顺序文本，original、target 为前后完整段落。
    返回值 每个原文本节点的新内容序列。
    """
    ends = list(accumulate(len(part) for part in parts))
    output = [[] for _ in parts]
    for tag, left, right, start, stop in SequenceMatcher(None, original, target, autojunk=False).get_opcodes():
        index = min(bisect_right(ends, left), len(parts) - 1)
        if tag != "equal":
            output[index].append(target[start:stop])
            continue
        while left < right:
            length = min(right, ends[index]) - left
            output[index].append(target[start:start + length])
            left += length
            start += length
            index += 1
    return ["".join(fragments) for fragments in output]


def update_text_node(node, text):
    """用途 替换一个文字节点并保留同一 Run 中的其他 XML 元素。
    参数 node 为原文本节点，text 为新文本，可含制表或软换行。
    返回值 无。
    """
    if node.tag == qn("w:t") and "\t" not in text and "\n" not in text:
        node.text = text
        if text.strip() != text:
            node.set(qn("xml:space"), "preserve")
        return
    append_text(node.getparent(), text, before=node)
    node.getparent().remove(node)


def append_text(run, text, before=None):
    """用途 生成 Word 识别的文本、制表和软换行元素。
    参数 run 为现存的 OOXML Run，text 为待插入文字，before 为可选插入锚点。
    返回值 无。
    """
    sibling = OxmlElement("w:r")
    sibling.text = text
    for child in list(sibling):
        if before is None:
            run.append(child)
        else:
            before.addprevious(child)


def write_private_map(path, values):
    """用途 将含原件正文的坐标表输出到仅当前用户可读写的本机文件。
    参数 path 为输出路径，values 为坐标文本映射。
    返回值 无。
    """
    path.parent.mkdir(parents=True, exist_ok=True)
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as stream:
        os.fchmod(stream.fileno(), 0o600)
        json.dump(values, stream, ensure_ascii=False, indent=2)
        stream.write("\n")


def main():
    """用途 解析命令行、打开原件并输出坐标表或带改动的两份副本。
    参数 无，命令行接受 extract 或 apply 以及原件与输出路径。
    返回值 无，输入不合法时由命令行报告错误。
    """
    parser = argparse.ArgumentParser(description=__doc__)
    subcommands = parser.add_subparsers(dest="mode", required=True)
    for mode in ("extract", "apply"):
        command = subcommands.add_parser(mode)
        command.add_argument("--form", required=True, type=Path)
        command.add_argument("--report", required=True, type=Path)
        command.add_argument("--out", required=True, type=Path)
        if mode == "apply":
            command.add_argument("--patch", required=True, type=Path)
    args = parser.parse_args()
    sources = {kind: getattr(args, kind) for kind in OUTPUT_NAMES}
    if any(path.suffix.lower() != ".docx" for path in sources.values()):
        parser.error("仅接受 DOCX 副本。旧版 DOC 请先用 LibreOffice 转成 DOCX。")
    targets = [args.out] if args.mode == "extract" else [args.out / name for name in OUTPUT_NAMES.values()]
    if {target.resolve() for target in targets} & {source.resolve() for source in sources.values()}:
        parser.error("输出路径不得覆盖原件。")
    documents = {kind: Document(path) for kind, path in sources.items()}
    if args.mode == "extract":
        write_private_map(args.out, extract_map(documents))
        return
    apply_patches(documents, json.loads(args.patch.read_text(encoding="utf-8")))
    args.out.mkdir(parents=True, exist_ok=True)
    for kind, document in documents.items():
        document.save(args.out / OUTPUT_NAMES[kind])


if __name__ == "__main__":
    main()
