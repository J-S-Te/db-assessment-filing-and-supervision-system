"""用独立的合成 Word 文件验证坐标和版式保留。"""

import io
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from docx import Document
from docx.enum.text import WD_ALIGN_PARAGRAPH
from docx.oxml import OxmlElement
from docx.shared import Pt

from scripts.benchmark.docx_patcher import apply_patches, coordinates


class DocxPatcherTest(unittest.TestCase):
    """验证坐标去重、物理结构保留、输出副本和失败原子性。"""

    def test_extract_keeps_first_logical_coordinate_for_merged_cells(self):
        """用途 验证跨行跨列的单元格只有首个逻辑坐标。
        参数 self 为测试实例。
        返回值 无。
        """
        doc = Document()
        doc.add_paragraph("备案材料")
        doc.add_paragraph()
        table = doc.add_table(3, 3)
        table.cell(0, 0).merge(table.cell(1, 1)).text = "合并字段"
        table.cell(2, 2).text = "下游字段"

        mapped = coordinates(doc, "form")

        self.assertEqual(mapped["form:p:0"].text, "备案材料")
        self.assertEqual(mapped["form:t:0:r:0:c:0"].text, "合并字段")
        self.assertNotIn("form:t:0:r:1:c:0", mapped)
        self.assertNotIn("form:t:0:r:0:c:1", mapped)
        self.assertEqual(mapped["form:t:0:r:2:c:2"].text, "下游字段")
        self.assertIn("form:p:1", mapped)

    def test_apply_keeps_cell_style_and_existing_graphics(self):
        """用途 验证填值不破坏合并、底纹、对齐样式、字体与内嵌图形。
        参数 self 为测试实例。
        返回值 无。
        """
        doc = Document()
        table = doc.add_table(2, 2)
        cell = table.cell(0, 0).merge(table.cell(1, 1))
        cell._tc.get_or_add_tcPr().append(OxmlElement("w:shd"))
        before_merge = [(item.tag, dict(item.attrib)) for item in doc.element.xpath(".//w:vMerge | .//w:gridSpan | .//w:shd")]
        paragraph = cell.paragraphs[0]
        paragraph.alignment = WD_ALIGN_PARAGRAPH.CENTER
        run = paragraph.add_run("☑旧名称")
        run.font.name = "Arial"
        run.font.size = Pt(17)
        picture = OxmlElement("w:drawing")
        run._r.append(picture)
        second = cell.add_paragraph("保存第二段")
        second.alignment = WD_ALIGN_PARAGRAPH.RIGHT
        second.runs[0].bold = True

        apply_patches({"form": doc}, [{
            "loc": "form:t:0:r:0:c:0", "new_text": "☑新名称\n保存第二段"
        }])

        saved = io.BytesIO()
        doc.save(saved)
        output = Document(saved)
        changed = output.tables[0].cell(0, 0)
        changed_run = changed.paragraphs[0].runs[0]
        self.assertEqual(changed.text, "☑新名称\n保存第二段")
        self.assertEqual(changed.paragraphs[0].alignment, WD_ALIGN_PARAGRAPH.CENTER)
        self.assertEqual(changed_run.font.name, "Arial")
        self.assertEqual(changed_run.font.size, Pt(17))
        self.assertEqual(len(changed_run._r.xpath("./w:drawing")), 1)
        self.assertTrue(changed.paragraphs[1].runs[0].bold)
        self.assertEqual(changed.paragraphs[1].alignment, WD_ALIGN_PARAGRAPH.RIGHT)
        after_merge = [(item.tag, dict(item.attrib)) for item in output.element.xpath(".//w:vMerge | .//w:gridSpan | .//w:shd")]
        self.assertEqual(before_merge, after_merge)

    def test_apply_keeps_unaffected_runs_and_page_break(self):
        """用途 验证分 run 标题的非目标文字和分页符仍保留。
        参数 self 为测试实例。
        返回值 无。
        """
        doc = Document()
        para = doc.add_paragraph()
        para.add_run("原标题").italic = True
        keep = para.add_run("附注")
        keep.bold = True
        page_break = OxmlElement("w:br")
        page_break.set("{http://schemas.openxmlformats.org/wordprocessingml/2006/main}type", "page")
        keep._r.append(page_break)

        apply_patches({"report": doc}, [{"loc": "report:p:0", "new_text": "新标题附注"}])

        self.assertEqual(para.runs[0].text, "新标题")
        self.assertTrue(para.runs[0].italic)
        self.assertEqual(para.runs[1].text, "附注")
        self.assertTrue(para.runs[1].bold)
        self.assertEqual(para.runs[1]._r.xpath("w:br"), [page_break])

    def test_apply_validates_all_coordinates_before_mutation(self):
        """用途 验证补丁后段地址错误时前段不会写入。
        参数 self 为测试实例。
        返回值 无。
        """
        doc = Document()
        para = doc.add_paragraph("填写前")
        for invalid in ("report:p:1", "report:p:0"):
            with self.subTest(location=invalid), self.assertRaises(ValueError):
                apply_patches({"report": doc}, [
                    {"loc": "report:p:0", "new_text": "填写后"},
                    {"loc": invalid, "new_text": "重复或无效"},
                ])
            self.assertEqual(para.text, "填写前")

    def test_cli_writes_copies_and_omits_blank_coordinates_from_map(self):
        """用途 从实际命令行验证提取结构、可填空白值及原件保持。
        参数 self 为测试实例。
        返回值 无。
        """
        script = Path(__file__).with_name("docx_patcher.py")
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            form, report = root / "input-form.docx", root / "input-report.docx"
            for path, title in ((form, "表单"), (report, "报告")):
                doc = Document()
                doc.add_paragraph(title)
                doc.add_paragraph()
                doc.save(path)
            source_bytes = (form.read_bytes(), report.read_bytes())

            table_map = root / "workdir" / "doc_map.json"
            sources = ["--form", str(form), "--report", str(report)]
            subprocess.run([sys.executable, script, "extract", *sources, "--out", table_map], check=True)
            self.assertEqual(json.loads(table_map.read_text()), {"form:p:0": "表单", "report:p:0": "报告"})

            patch_file = root / "patch.json"
            patch_file.write_text(json.dumps({"loc": "report:p:1", "new_text": "可填空段"}, ensure_ascii=False))
            outputs = root / "case"
            subprocess.run([
                sys.executable, script, "apply", *sources, "--patch", patch_file, "--out", outputs
            ], check=True)
            self.assertEqual(Document(outputs / "定级报告.docx").paragraphs[1].text, "可填空段")
            self.assertEqual(Document(outputs / "备案表.docx").paragraphs[0].text, "表单")
            self.assertEqual((form.read_bytes(), report.read_bytes()), source_bytes)
